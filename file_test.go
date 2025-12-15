package file

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func RandomFile(t *testing.T, n int64) *os.File {
	t.Helper()

	f, err := os.CreateTemp("", t.Name())

	if err != nil {
		t.Fatalf("os.CreateTemp(%q, %q): %v\n", "", t.Name(), err)
	}

	if _, err := io.CopyN(f, rand.Reader, n); err != nil {
		t.Fatalf("io.CopyN(f, rand.Reader, %v): %v\n", n, err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("f.Seek(0, io.SeekStart): %v\n", err)
	}

	t.Cleanup(func() {
		os.Remove(f.Name())
	})

	return f
}

type store struct {
	dir string
}

func TmpStore(t *testing.T) Store {
	t.Helper()

	return store{
		dir: t.TempDir(),
	}
}

func (s store) error(op, path string, err error) error {
	return &fs.PathError{
		Op:   op,
		Path: path,
		Err:  err,
	}
}

func (s store) path(name string) string {
	return filepath.Join(s.dir, name)
}

func (s store) Open(name string) (fs.File, error) {
	f, err := os.Open(s.path(name))

	if err != nil {
		return nil, s.error("open", name, err)
	}
	return f, nil
}

func (s store) Put(f fs.File) (fs.File, error) {
	info, err := f.Stat()

	if err != nil {
		return nil, err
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
	info, err := os.Stat(s.path(name))

	if err != nil {
		return nil, s.error("stat", name, err)
	}
	return info, err
}

func (s store) Sub(dir string) (Store, error) {
	subdir := s.path(dir)

	if err := os.MkdirAll(subdir, fs.FileMode(0750)); err != nil {
		return nil, s.error("sub", subdir, err)
	}

	return store{
		dir: subdir,
	}, nil
}

func (s store) ReadDir(name string) ([]fs.DirEntry, error) {
	return os.ReadDir(s.path(name))
}

func (s store) Remove(name string) error {
	if err := os.Remove(s.path(name)); err != nil {
		return s.error("remove", name, err)
	}
	return nil
}

func TestUniqueStore(t *testing.T) {
	s := UniqueStore(TmpStore(t))
	f := RandomFile(t, 32<<10)

	if _, err := s.Put(f); err != nil {
		t.Fatalf("s.Put(%v): %v\n", f, err)
	}

	if _, err := s.Put(f); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			t.Fatalf("err = %v, want = %v\n", err, fs.ErrExist)
		}
		goto cont
	}

	t.Fatalf("err = %v, want = %v\n", nil, fs.ErrExist)

cont:

	s, err := s.Sub("sub")

	if err != nil {
		t.Fatalf("s.Sub(%q): %v\n", "sub", err)
	}

	if _, err := s.Put(f); err != nil {
		t.Fatalf("s.Put(%v): %v\n", f, err)
	}

	if _, err := s.Put(f); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			t.Fatalf("err = %v, want = %v\n", err, fs.ErrExist)
		}
		return
	}
	t.Fatalf("err = %v, want = %v\n", nil, fs.ErrExist)
}

func TestHashStore(t *testing.T) {
	s := HashStore(TmpStore(t), sha256.New)
	f := RandomFile(t, 50<<20)

	sha256 := sha256.New()

	if _, err := io.Copy(sha256, f); err != nil {
		t.Fatalf("io.Copy(sha256, %v): %v\n", f, err)
	}

	hash := hex.EncodeToString(sha256.Sum(nil))

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("f.Seek(0, io.SeekStart): %v\n", err)
	}

	f2, err := s.Put(f)

	if err != nil {
		t.Fatalf("err = %v, want = %v\n", err, nil)
	}

	info, err := f2.Stat()

	if err != nil {
		t.Fatalf("err = %v, want = %v\n", err, nil)
	}

	if hash != info.Name() {
		t.Fatalf("hash = %v, want = %v\n", hash, info.Name())
	}

	sub, err := s.Sub("sub")

	if err != nil {
		t.Fatalf("s.Sub(%q): %v\n", "sub", err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("f.Seek(0, io.SeekStart): %v\n", err)
	}

	f2, err = sub.Put(f)

	if err != nil {
		t.Fatalf("err = %v, want = %v\n", err, nil)
	}

	info, err = f2.Stat()

	if err != nil {
		t.Fatalf("err = %v, want = %v\n", err, nil)
	}

	if hash != info.Name() {
		t.Fatalf("hash = %v, want = %v\n", hash, info.Name())
	}
}

func TestLimitedStore(t *testing.T) {
	s := LimitedStore(TmpStore(t), 32<<10)
	f := RandomFile(t, 32<<10)

	if _, err := s.Put(f); err != nil {
		t.Fatalf("s.Put(%v): %v\n", f, err)
	}

	s = LimitedStore(s, 32)

	if _, err := s.Put(f); err != nil {
		if !errors.Is(err, MaxSizeError(32)) {
			t.Fatalf("err = %v, want = %v\n", err, MaxSizeError(32))
		}
	}

	sub, err := s.Sub("sub")

	if err != nil {
		t.Fatalf("s.Sub(%q): %v\n", "sub", err)
	}

	if _, err := sub.Put(f); err != nil {
		if !errors.Is(err, MaxSizeError(32)) {
			t.Fatalf("err = %v, want = %v\n", err, MaxSizeError(32))
		}
		return
	}
	t.Fatalf("err = %v, want = %v\n", nil, MaxSizeError(32))
}

func TestWriteOnlyStore(t *testing.T) {
	s := WriteOnlyStore(TmpStore(t))
	f := RandomFile(t, 32<<10)

	if _, err := s.Put(f); err != nil {
		t.Fatalf("s.Put(%v): %v\n", f, err)
	}

	if _, err := s.Open(f.Name()); err != nil {
		if !errors.Is(err, ErrWriteOnly) {
			t.Fatalf("err = %v, want = %v\n", err, ErrWriteOnly)
		}
	}

	if _, err := s.Sub("sub"); err != nil {
		if !errors.Is(err, ErrWriteOnly) {
			t.Fatalf("err = %v, want = %v\n", err, ErrWriteOnly)
		}
	}

	if _, err := s.Stat(f.Name()); err != nil {
		if !errors.Is(err, ErrWriteOnly) {
			t.Fatalf("err = %v, want = %v\n", err, ErrWriteOnly)
		}
	}

	if err := s.Remove(f.Name()); err != nil {
		if !errors.Is(err, ErrWriteOnly) {
			t.Fatalf("err = %v, want = %v\n", err, ErrWriteOnly)
		}
		return
	}
	t.Fatalf("err = %v, want = %v\n", nil, ErrWriteOnly)
}

func TestReadOnlyStore(t *testing.T) {
	s := TmpStore(t)
	f := RandomFile(t, 32<<10)

	if _, err := s.Put(f); err != nil {
		t.Fatal(err)
	}

	s = ReadOnlyStore(s)

	if _, err := s.Open(filepath.Base(f.Name())); err != nil {
		t.Fatalf("s.Open(%q): %v\n", filepath.Base(f.Name()), err)
	}

	s, err := s.Sub("sub")

	if err != nil {
		t.Fatalf("s.Sub(%q): %v\n", "sub", err)
	}

	if _, err := s.Open(filepath.Base(f.Name())); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("err = %v, want = %v\n", err, fs.ErrNotExist)
		}
	}

	if _, err := s.Put(f); err != nil {
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("err = %v, want = %v\n", err, ErrReadOnly)
		}
	}

	if err := s.Remove(f.Name()); err != nil {
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("err = %v, want = %v\n", err, ErrReadOnly)
		}
		return
	}
	t.Fatalf("err = %v, want = %v\n", nil, ErrReadOnly)
}
