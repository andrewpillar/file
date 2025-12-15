package disk

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrewpillar/file"
)

type ErrorFile struct {
	Err error
}

func (f ErrorFile) Stat() (fs.FileInfo, error) { return nil, f.Err }
func (f ErrorFile) Read([]byte) (int, error)   { return 0, f.Err }
func (f ErrorFile) Close() error               { return f.Err }

func RandomFile(t *testing.T, n int64) *os.File {
	t.Helper()

	f, err := os.CreateTemp("", t.Name())

	if err != nil {
		t.Fatalf("os.CreateTemp(%q, %q): %v\n", "", t.Name(), err)
	}

	if _, err := io.CopyN(f, rand.Reader, n); err != nil {
		t.Fatalf("io.CopyN(f, rand.Reader, %d): %v\n", n, err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("f.Seek(0, io.SeekStart): %v\n", err)
	}

	t.Cleanup(func() {
		os.Remove(f.Name())
	})

	return f
}

func NewStore(t *testing.T) (file.Store, string) {
	t.Helper()

	dir := t.TempDir()

	return New(dir), dir
}

func TestPath(t *testing.T) {
	s, dir := NewStore(t)

	store := s.(store)

	tests := []struct {
		path string
		want string
	}{
		{"", dir},
		{"../../../", dir},
		{"///../../.././//.././dir/file", filepath.Join(dir, "dir", "file")},
	}

	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			t.Parallel()

			if path := store.path(test.path); path != test.want {
				t.Errorf("store.path(%q) = %v, want = %v\n", test.path, path, test.want)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	store, _ := NewStore(t)

	tests := []struct {
		name string
		fn   func(*testing.T, file.Store) error
		want error
	}{
		{
			`store.Open("file")`,
			func(t *testing.T, store file.Store) error {
				_, err := store.Open("file")
				return err
			},
			fs.ErrNotExist,
		},
		{
			`store.Put(f)`,
			func(t *testing.T, store file.Store) error {
				_, err := store.Put(ErrorFile{Err: fs.ErrPermission})
				return err
			},
			fs.ErrPermission,
		},
		{
			`store.Stat("file")`,
			func(t *testing.T, store file.Store) error {
				_, err := store.Stat("file")
				return err
			},
			fs.ErrNotExist,
		},
		{
			`store.Remove("file")`,
			func(t *testing.T, store file.Store) error {
				_, err := store.Stat("remove")
				return err
			},
			fs.ErrNotExist,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			err := test.fn(t, store)

			if !errors.Is(err, test.want) {
				t.Errorf("err = %v, want = %v\n", err, test.want)
			}
		})
	}
}

func TestDiskStore(t *testing.T) {
	file := RandomFile(t, 32<<10)
	store, dir := NewStore(t)

	f, err := store.Put(file)

	if err != nil {
		t.Fatalf("store.Put(%v): %v\n", file, err)
	}

	defer f.Close()

	info, err := store.Stat(filepath.Base(file.Name()))

	if err != nil {
		t.Fatalf("store.Stat(%q): %v\n", filepath.Base(file.Name()), err)
	}

	f, err = store.Open(info.Name())

	if err != nil {
		t.Fatalf("store.Open(%q): %v\n", info.Name(), err)
	}

	sub, err := store.Sub("sub")

	if err != nil {
		t.Fatalf("store.Sub(%q): %v\n", "sub", err)
	}

	f, err = sub.Put(f)

	if err != nil {
		t.Fatalf("sub.Put(%v): %v\n", f, err)
	}

	src, err := os.Open(filepath.Join(dir, "sub", info.Name()))

	if err != nil {
		t.Fatalf("os.Open(%q): %v\n", filepath.Join(dir, "sub", info.Name()), err)
	}

	defer src.Close()

	if err := sub.Remove(info.Name()); err != nil {
		t.Fatalf("sub.Remove(%q): %v\n", info.Name(), err)
	}

	if _, err := os.Open(filepath.Join(dir, "sub", info.Name())); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want = %v\n", err, os.ErrNotExist)
		}
	}

	f, err = store.Open(info.Name())

	if err != nil {
		t.Fatalf("store.Open(%q): %v\n", info.Name(), err)
	}

	if err := store.Remove(info.Name()); err != nil {
		t.Fatalf("store.Remove(%q): %v\n", info.Name(), err)
	}
}
