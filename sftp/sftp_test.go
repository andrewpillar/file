package sftp

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrewpillar/file"

	"github.com/gliderlabs/ssh"

	"github.com/pkg/sftp"

	gossh "golang.org/x/crypto/ssh"
)

type Handler struct {
	T   *testing.T
	Dir string
}

func NewHandler(t *testing.T) sftp.Handlers {
	t.Helper()

	dir := t.TempDir()

	h := Handler{
		T:   t,
		Dir: dir,
	}

	return sftp.Handlers{
		FileGet:  h,
		FilePut:  h,
		FileCmd:  h,
		FileList: h,
	}
}

func (h Handler) Path(name string) string {
	return filepath.Join(h.Dir, name)
}

func (h Handler) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	path := h.Path(r.Filepath)

	h.T.Log(r.Method, path)

	f, err := os.Open(path)

	if err != nil {
		return nil, err
	}
	return f, nil
}

func (h Handler) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	path := h.Path(r.Filepath)

	h.T.Log(r.Method, path)

	var flags int

	pflags := r.Pflags()

	if pflags.Read {
		if pflags.Write {
		} else {
			h.T.Log("setting rdonly")
			flags |= os.O_RDONLY
		}
	}
	if pflags.Write {
		if pflags.Read {
			flags |= os.O_RDWR
		} else {
			h.T.Log("setting wronly")
			flags |= os.O_WRONLY
		}
	}
	if pflags.Creat {
		flags |= os.O_CREATE
	}
	if pflags.Trunc {
		flags |= os.O_TRUNC
	}
	if pflags.Excl {
		flags |= os.O_EXCL
	}

	f, err := os.OpenFile(path, flags, os.FileMode(0644))

	if err != nil {
		return nil, err
	}
	return f, nil
}

func (h Handler) Filecmd(r *sftp.Request) error {
	path := h.Path(r.Filepath)

	switch r.Method {
	case "Remove":
		return os.Remove(path)
	case "Rename":
		return os.Rename(path, h.Path(r.Target))
	case "Mkdir":
		return os.Mkdir(path, os.FileMode(0755))
	case "Rmdir":
		return os.Remove(path)
	case "Setstat":
		return nil
	default:
		return errors.New("unknown file command: " + r.Method)
	}
}

type fileList []os.FileInfo

func (l fileList) ListAt(arr []os.FileInfo, off int64) (int, error) {
	if off >= int64(len(l)) {
		return 0, io.EOF
	}

	n := copy(arr, l[off:])

	if n < len(l) {
		return 0, errors.New("short write")
	}
	return n, nil
}

func (h Handler) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	path := h.Path(r.Filepath)

	switch r.Method {
	case "List":
		ents, err := os.ReadDir(path)

		if err != nil {
			return nil, err
		}

		arr := make([]os.FileInfo, 0, len(ents))

		for _, ent := range ents {
			info, err := ent.Info()

			if err != nil {
				h.T.Errorf("ent.Info(): %v\n", err)
				continue
			}
			arr = append(arr, info)
		}
		return fileList(arr), nil
	case "Stat":
		info, err := os.Stat(path)

		if err != nil {
			return nil, err
		}

		return fileList([]os.FileInfo{
			info,
		}), nil
	default:
		return nil, errors.New("unknown list command: " + r.Method)
	}
}

func SSHHandler(t *testing.T) ssh.Handler {
	return func(sess ssh.Session) {
		cmd := sess.RawCommand()

		t.Log(cmd)
		io.WriteString(sess, cmd)
	}
}

func SFTPHandler(t *testing.T) ssh.SubsystemHandler {
	t.Helper()

	h := NewHandler(t)

	return func(sess ssh.Session) {
		srv := sftp.NewRequestServer(sess, h)

		if err := srv.Serve(); err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("srv.Serve(): %v\n", err)
			}
		}
	}
}

func NewSSHServer(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:")

	if err != nil {
		t.Fatalf("net.Listen(%q, %q): %v\n", "tcp", "127.0.0.1:", err)
	}

	t.Cleanup(func() {
		ln.Close()
	})

	opts := []ssh.Option{
		ssh.PasswordAuth(func(ssh.Context, string) bool { return true }),
		func(srv *ssh.Server) error {
			srv.SubsystemHandlers = make(map[string]ssh.SubsystemHandler)

			srv.SubsystemHandlers["sftp"] = SFTPHandler(t)
			return nil
		},
	}

	go func() {
		ssh.Serve(ln, SSHHandler(t), opts...)
	}()

	return ln.Addr().String()
}

func NewStore(t *testing.T) file.Store {
	t.Helper()

	addr := NewSSHServer(t)

	cfg := gossh.ClientConfig{
		User: t.Name(),
		Auth: []gossh.AuthMethod{
			gossh.Password(""),
		},
		HostKeyCallback: gossh.HostKeyCallback(
			func(string, net.Addr, gossh.PublicKey) error { return nil },
		),
	}

	sshcli, err := gossh.Dial("tcp", addr, &cfg)

	if err != nil {
		t.Fatalf("gossh.Dial(%q, %q, %v): %v\n", "tcp", addr, &cfg, err)
	}

	t.Cleanup(func() {
		sshcli.Close()
	})

	cli, err := sftp.NewClient(sshcli)

	if err != nil {
		t.Fatalf("sftp.New(sshcli): %v\n", err)
	}

	t.Cleanup(func() {
		cli.Close()
	})
	return New(cli, ".")
}

func GenerateFile(t *testing.T, name string) (*os.File, []byte) {
	t.Helper()

	f, err := os.Create(name)

	if err != nil {
		t.Fatalf("os.Create(%q): %v\n", name, err)
	}

	sha256 := sha256.New()

	if _, err := io.CopyN(f, io.TeeReader(rand.Reader, sha256), 32<<10); err != nil {
		t.Fatalf("io.CopyN(f, io.TeeReader(rand.Reader, sha256), 32 << 10): %v\n", err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("f.Seek(0, io.SeekStart): %v\n", err)
	}

	t.Cleanup(func() {
		os.Remove(f.Name())
	})

	return f, sha256.Sum(nil)
}

func TestSFTP(t *testing.T) {
	s := NewStore(t)

	if _, err := s.Open("file.dat"); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("s.Open(%q): %v\n", "file.txt", err)
		}
	}

	f, checksum := GenerateFile(t, "file.dat")

	if _, err := s.Put(f); err != nil {
		t.Fatalf("s.Put(f): %v\n", err)
	}

	info, err := s.Stat("file.dat")

	if err != nil {
		t.Fatalf("s.Stat(%q): %v\n", "file.dat", err)
	}

	if name := info.Name(); name != "file.dat" {
		t.Fatalf("info.Name() = %v, want = file.dat\n", name)
	}

	if size := info.Size(); size != 32<<10 {
		t.Fatalf("info.Size() = %v, want = %v\n", size, 32<<10)
	}

	f2, err := s.Open("file.dat")

	if err != nil {
		t.Fatalf("s.Open(%q): %v\n", "file.dat", err)
	}

	sha256 := sha256.New()

	if _, err := io.Copy(sha256, f2); err != nil {
		t.Fatalf("io.Copy(sha256, f2): %v\n", err)
	}

	sum := sha256.Sum(nil)

	if !bytes.Equal(checksum, sum) {
		t.Fatalf("checksum = %x, want = %x\n", sum, checksum)
	}

	sub, err := s.Sub("sub")

	if err != nil {
		t.Fatalf("s.Sub(%q): %v\n", "sub", err)
	}

	if _, err := sub.Put(f2); err != nil {
		t.Fatalf("sub.Put(f2): %v\n", err)
	}

	if err := s.Remove("file.dat"); err != nil {
		t.Fatalf("sub.Remove(%q): %v\n", "file.dat", err)
	}
}
