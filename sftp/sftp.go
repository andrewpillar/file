package sftp

import (
	"errors"
	"io"
	"io/fs"

	"github.com/andrewpillar/file"

	"github.com/pkg/sftp"
)

type store struct {
	cli *sftp.Client
	dir string
}

func New(cli *sftp.Client, dir string) file.Store {
	return &store{
		cli: cli,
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

func (s *store) path(name string) string {
	return s.cli.Join(s.dir, name)
}

func (s *store) Open(name string) (fs.File, error) {
	name = s.path(name)

	f, err := s.cli.Open(name)

	if err != nil {
		return nil, s.error("open", name, err)
	}
	return f, nil
}

func (s *store) Put(f fs.File) (fs.File, error) {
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

	name := info.Name()

	dst, err := s.cli.Create(s.path(name))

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

func (s *store) Stat(name string) (fs.FileInfo, error) {
	name = s.path(name)

	info, err := s.cli.Stat(name)

	if err != nil {
		return nil, s.error("stat", name, err)
	}
	return info, err
}

func (s store) Sub(dir string) (file.Store, error) {
	subdir := s.path(dir)

	if err := s.cli.MkdirAll(subdir); err != nil {
		return nil, s.error("sub", subdir, err)
	}
	return New(s.cli, subdir), nil
}

func (s store) ReadDir(name string) ([]fs.DirEntry, error) {
	name = s.path(name)

	infos, err := s.cli.ReadDir(name)

	ents := make([]fs.DirEntry, 0, len(infos))

	for _, info := range infos {
		ents = append(ents, fs.FileInfoToDirEntry(info))
	}
	return ents, err
}

func (s store) Remove(name string) error {
	name = s.path(name)

	if err := s.cli.Remove(name); err != nil {
		return s.error("remove", name, err)
	}
	return nil
}
