package file

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Store represents a storage backend for a file.
//
// This interface implements the [io.fs.FS], [io.fs.SubFS], [io.fs.ReadDirFS],
// and [io.fs.StatFS] interfaces.
type Store interface {
	// Open opens the named file.
	Open(name string) (fs.File, error)

	// Put stores the given file in the underlying storage backend. This
	// returns the newly stored file. The returned file should be reset to the
	// starting position for reading.
	Put(f fs.File) (fs.File, error)

	// Stat returns the [io.fs.FileInfo] for the named file.
	Stat(name string) (fs.FileInfo, error)

	// Sub returns a new store correspodning with the named dir.
	Sub(dir string) (Store, error)

	// ReadDir reads the named directory and returns the list of entries.
	ReadDir(name string) ([]fs.DirEntry, error)

	// Remove the named file from the backend.
	Remove(name string) error
}

type uniqueStore struct {
	Store
}

// UniqueStore returns a store that prevents duplicate files being stored in it.
// If a duplicate file is placed in the store, then the [io.fs.ErrExist] error
// is returned.
//
// Any sub stores returned via Sub will also have this limitation imposed upon
// them.
func UniqueStore(s Store) Store {
	return uniqueStore{
		Store: s,
	}
}

func (s uniqueStore) Put(f fs.File) (fs.File, error) {
	info, err := f.Stat()

	if err != nil {
		return nil, err
	}

	if _, err := s.Stat(info.Name()); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return s.Store.Put(f)
		}
		return nil, &fs.PathError{Op: "put", Path: info.Name(), Err: err}
	}
	return nil, &fs.PathError{Op: "put", Path: info.Name(), Err: fs.ErrExist}
}

func (s uniqueStore) Sub(dir string) (Store, error) {
	sub, err := s.Store.Sub(dir)

	if err != nil {
		return nil, err
	}
	return UniqueStore(sub), nil
}

type hashStore struct {
	Store

	hash func() hash.Hash
}

// HashStore returns a stoe that will store all files against the given hash
// of their content.
//
// Any sub stores returned via Sub will also have the files stored agains the
// given hash of their content.
func HashStore(s Store, hash func() hash.Hash) Store {
	return &hashStore{
		Store: s,
		hash:  hash,
	}
}

func (s *hashStore) Sub(dir string) (Store, error) {
	sub, err := s.Store.Sub(dir)

	if err != nil {
		return nil, err
	}
	return HashStore(sub, s.hash), nil
}

type file struct {
	io.ReadCloser

	name    string
	size    int64
	modTime time.Time
}

const maxFileMemory = 32 << 20

// New takes the given [io.ReadCloser] and turns it into an [io.fs.File] with
// the given name. The contents of the ReadCloser is read into memory. If the
// size of the data read exceeds 32MB, then a temporary file is created to
// store the contents. If the ReadCloser is actually an [os.File], then no
// content is read, and the fs.File is returned with the given name.
func New(name string, rc io.ReadCloser) (fs.File, error) {
	if f, ok := rc.(*os.File); ok {
		info, err := f.Stat()

		if err != nil {
			return nil, err
		}

		return &file{
			ReadCloser: f,
			name:       name,
			size:       info.Size(),
			modTime:    info.ModTime(),
		}, nil
	}

	var buf bytes.Buffer

	n, err := io.CopyN(&buf, rc, maxFileMemory+1)

	if err != nil {
		return nil, err
	}

	size := int64(buf.Len())

	if n > maxFileMemory {
		tmp, err := os.CreateTemp("", "file.New-*")

		if err != nil {
			return nil, err
		}

		if _, err := io.Copy(tmp, &buf); err != nil {
			return nil, err
		}

		n, err := io.Copy(tmp, rc)

		if err != nil {
			return nil, err
		}

		size += n
		rc = tmp
	}

	return &file{
		ReadCloser: rc,
		name:       name,
		size:       size,
		modTime:    time.Now(),
	}, nil
}

var reTmpFile = regexp.MustCompile("file.New-(.+)")

// Cleanup removes the given file if it was a temporary file stored on disk that
// was created via a call to [New].
func Cleanup(f fs.File) {
	if f, ok := f.(*file); ok {
		if f, ok := f.ReadCloser.(*os.File); ok {
			name := filepath.Base(f.Name())

			if reTmpFile.Match([]byte(name)) {
				os.Remove(f.Name())
			}
		}
	}
}

func (f *file) Stat() (fs.FileInfo, error) { return f, nil }
func (f *file) Read(p []byte) (int, error) { return f.ReadCloser.Read(p) }
func (f *file) Close() error               { return f.ReadCloser.Close() }

func (f *file) Name() string       { return f.name }
func (f *file) Size() int64        { return f.size }
func (f *file) Mode() fs.FileMode  { return fs.FileMode(0444) }
func (f *file) ModTime() time.Time { return f.modTime }
func (f *file) IsDir() bool        { return false }
func (f *file) Sys() any           { return nil }

const maxHashMemory = 32 << 20

func (s *hashStore) Put(src fs.File) (fs.File, error) {
	var buf bytes.Buffer

	h := s.hash()

	tr := io.TeeReader(src, h)

	n, err := io.CopyN(&buf, tr, maxHashMemory+1)

	if err != nil {
		if !errors.Is(err, io.EOF) {
			return nil, err
		}
	}

	f := file{
		ReadCloser: io.NopCloser(&buf),
		size:       int64(buf.Len()),
		modTime:    time.Now(),
	}

	if n > maxHashMemory {
		tmp, err := os.CreateTemp("", "file.hashStore.Put-*")

		if err != nil {
			return nil, err
		}

		defer os.Remove(tmp.Name())
		defer tmp.Close()

		if _, err := tmp.Write(buf.Bytes()); err != nil {
			return nil, err
		}

		n, err := io.Copy(tmp, tr)

		if err != nil {
			return nil, err
		}

		f.ReadCloser = tmp
		f.size += int64(n)
	}

	f.name = hex.EncodeToString(h.Sum(nil))

	return s.Store.Put(&f)
}

type limitedStore struct {
	Store

	limit int64
}

// LimitedStore returns a store that limits the size of files put inside it to
// n bytes. If any file exceeds this limit then the [MaxSizeError] is returned.
//
// Any sub stores returned via Sub will also have this limitation imposed upon
// them.
func LimitedStore(s Store, n int64) Store {
	if l, ok := s.(*limitedStore); ok {
		return &limitedStore{
			Store: l.Store,
			limit: n,
		}
	}

	return &limitedStore{
		Store: s,
		limit: n,
	}
}

func (s *limitedStore) Sub(dir string) (Store, error) {
	sub, err := s.Store.Sub(dir)

	if err != nil {
		return nil, err
	}
	return LimitedStore(sub, s.limit), nil
}

func humanSize(n int64) string {
	units := [...]string{"B", "KB", "MB", "GB", "TB"}
	i := 0

	for ; n >= 1024; i++ {
		n /= 1024
	}
	return fmt.Sprintf("%d %s", n, units[i])
}

type MaxSizeError int64

func (e MaxSizeError) Error() string {
	return fmt.Sprintf("cannot be larger than %s in size", humanSize(int64(e)))
}

func (s *limitedStore) Put(f fs.File) (fs.File, error) {
	info, err := f.Stat()

	if err != nil {
		return nil, err
	}

	if info.Size() > s.limit {
		return nil, &fs.PathError{
			Op:   "put",
			Path: info.Name(),
			Err:  MaxSizeError(s.limit),
		}
	}
	return s.Store.Put(f)
}

type writeOnlyStore struct {
	Store
}

// WriteOnlyStore returns a store that prevents any reading. Any calls to
// Open, Stat, Sub, ReadDir, Remove, will result in the [ErrWriteOnly] error.
func WriteOnlyStore(s Store) Store {
	return writeOnlyStore{
		Store: s,
	}
}

var ErrWriteOnly = errors.New("write only")

func (s writeOnlyStore) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{
		Op:   "open",
		Path: name,
		Err:  ErrWriteOnly,
	}
}

func (s writeOnlyStore) Sub(dir string) (Store, error) {
	return nil, &fs.PathError{
		Op:   "sub",
		Path: dir,
		Err:  ErrWriteOnly,
	}
}

func (s writeOnlyStore) Stat(name string) (fs.FileInfo, error) {
	return nil, &fs.PathError{
		Op:   "stat",
		Path: name,
		Err:  ErrWriteOnly,
	}
}

func (s writeOnlyStore) ReadDir(name string) ([]fs.DirEntry, error) {
	return nil, &fs.PathError{
		Op:   "readdir",
		Path: name,
		Err:  ErrWriteOnly,
	}
}

func (s writeOnlyStore) Remove(name string) error {
	return &fs.PathError{
		Op:   "remove",
		Path: name,
		Err:  ErrWriteOnly,
	}
}

type readOnlyStore struct {
	Store
}

// ReadOnlyStore returns a store that prevents any writing. Any calls to Put,
// or Remove will result in the [ErrReadOnly] error.
func ReadOnlyStore(s Store) Store {
	return readOnlyStore{
		Store: s,
	}
}

var ErrReadOnly = errors.New("read only")

func (s readOnlyStore) Sub(dir string) (Store, error) {
	sub, err := s.Store.Sub(dir)

	if err != nil {
		return nil, err
	}
	return ReadOnlyStore(sub), nil
}

func (s readOnlyStore) Put(f fs.File) (fs.File, error) {
	return nil, ErrReadOnly
}

func (s readOnlyStore) Remove(name string) error {
	return &fs.PathError{
		Op:   "remove",
		Path: name,
		Err:  ErrReadOnly,
	}
}
