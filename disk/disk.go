package disk

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/andrewpillar/file"
)

type store struct {
	dir string
}

// New returns a new [file.Store] at the named directory.
func New(dir string) file.Store {
	return store{
		dir: dir,
	}
}

func (s store) error(op, path string, err error) error {
	return &fs.PathError{
		Op:   op,
		Path: path,
		Err:  err,
	}
}

func (s store) clean(path string) string {
	parts := strings.Split(path, string(os.PathSeparator))

	cleaned := make([]string, 0, len(parts))

	for _, part := range parts {
		if part == "." || part == ".." {
			continue
		}
		cleaned = append(cleaned, part)
	}
	return strings.Join(cleaned, string(os.PathSeparator))
}

func (s store) path(name string) string {
	return filepath.Join(s.dir, s.clean(name))
}

func (s store) Open(name string) (fs.File, error) {
	return os.Open(s.path(name))
}

func (s store) Put(f fs.File) (fs.File, error) {
	info, err := f.Stat()

	if err != nil {
		return nil, err
	}

	if info.IsDir() {
		return nil, &fs.PathError{
			Op:   "put",
			Path: info.Name(),
			Err:  errors.New("is a directory"),
		}
	}

	name := s.path(info.Name())

	dst, err := os.Create(name)

	if err != nil {
		return nil, s.error("put", name, err)
	}

	if _, err := io.Copy(dst, f); err != nil {
		return nil, s.error("put", name, err)
	}

	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		return nil, s.error("put", name, err)
	}
	return dst, nil
}

func (s store) Stat(name string) (fs.FileInfo, error) {
	return os.Stat(s.path(name))
}

const defaultDirMode = 750

func (s store) Sub(dir string) (file.Store, error) {
	subdir := s.path(dir)

	if err := os.MkdirAll(subdir, fs.FileMode(defaultDirMode)); err != nil {
		return nil, s.error("sub", subdir, err)
	}
	return New(subdir), nil
}

func (s store) ReadDir(name string) ([]fs.DirEntry, error) {
	return os.ReadDir(s.path(name))
}

func (s store) Remove(name string) error {
	return os.Remove(s.path(name))
}
