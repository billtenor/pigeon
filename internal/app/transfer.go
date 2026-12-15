package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/billtenor/pigeon/internal/binding"
	"github.com/billtenor/pigeon/internal/fileset"
	"github.com/billtenor/pigeon/internal/remote"
)

const workers = 16

const tmpSuffix = ".pigeon-tmp"

// upload copies files from the sync root to the remote directory.
func upload(b *binding.Binding, s *remote.Session, files []fileset.File) error {
	if len(files) == 0 {
		return nil
	}
	if b.Rsync {
		return rsync(b, files, "./", b.SSH+":"+b.Dir+"/")
	}
	dirs := &dirCache{s: s}
	var g errgroup.Group
	g.SetLimit(workers)
	for _, f := range files {
		g.Go(func() error {
			dst := path.Join(b.Dir, f.Path)
			if err := dirs.ensure(path.Dir(dst)); err != nil {
				return err
			}
			if f.IsLink() {
				_ = s.Remove(dst)
				return wrap("create symlink", dst, s.Symlink(f.Link, dst))
			}
			return wrap("upload", f.Path, uploadFile(s, filepath.Join(b.Root, filepath.FromSlash(f.Path)), dst, f))
		})
	}
	return g.Wait()
}

func uploadFile(s *remote.Session, src, dst string, f fileset.File) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + tmpSuffix
	out, err := s.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := s.Chmod(tmp, f.Mode.Perm()); err != nil {
		return err
	}
	mt := time.Unix(f.Mtime, 0)
	if err := s.Chtimes(tmp, mt, mt); err != nil {
		return err
	}
	return s.PosixRename(tmp, dst)
}

// download copies remote files into the sync root. Each file is written to a
// temporary name and renamed into place.
func download(b *binding.Binding, s *remote.Session, files []fileset.File) error {
	if len(files) == 0 {
		return nil
	}
	if b.Rsync {
		return rsync(b, files, b.SSH+":"+b.Dir+"/", "./")
	}
	var g errgroup.Group
	g.SetLimit(workers)
	for _, f := range files {
		g.Go(func() error {
			dst := filepath.Join(b.Root, filepath.FromSlash(f.Path))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			src := path.Join(b.Dir, f.Path)
			if f.IsLink() {
				target, err := s.ReadLink(src)
				if err != nil {
					return wrap("read symlink", f.Path, err)
				}
				_ = os.Remove(dst)
				return os.Symlink(target, dst)
			}
			return wrap("download", f.Path, downloadFile(s, src, dst, f))
		})
	}
	return g.Wait()
}

func downloadFile(s *remote.Session, src, dst string, f fileset.File) error {
	in, err := s.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + tmpSuffix
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := in.WriteTo(out); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, f.Mode.Perm()); err != nil {
		return err
	}
	mt := time.Unix(f.Mtime, 0)
	if err := os.Chtimes(tmp, mt, mt); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// rsync transfers the listed files from src to dst (one side remote). rsync
// preserves mtimes and permissions and renames each file into place.
// --ignore-times: pigeon already decided these files changed, and rsync's
// own size+seconds check would skip a same-size edit within the same second.
func rsync(b *binding.Binding, files []fileset.File, src, dst string) error {
	var list bytes.Buffer
	for _, f := range files {
		list.WriteString(f.Path)
		list.WriteByte(0)
	}
	cmd := exec.Command("rsync", "-rltp", "--ignore-times", "--protect-args", "--from0", "--files-from=-",
		"-e", remote.SSHCommand(), src, dst)
	cmd.Dir = b.Root
	cmd.Stdin = &list
	var stderr bytes.Buffer
	cmd.Stdout = os.Stderr
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rsync failed: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// removeRemote deletes remote files, ignoring ones already gone.
func removeRemote(b *binding.Binding, s *remote.Session, rels []string) error {
	var g errgroup.Group
	g.SetLimit(workers)
	for _, rel := range rels {
		g.Go(func() error {
			err := s.Remove(path.Join(b.Dir, rel))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return wrap("delete remote", rel, err)
			}
			return nil
		})
	}
	return g.Wait()
}

// removeLocal deletes local files, ignoring ones already gone.
func removeLocal(root string, rels []string) error {
	for _, rel := range rels {
		err := os.Remove(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// writeRemote writes data to a remote file through a temporary name.
func writeRemote(s *remote.Session, p string, data []byte) error {
	tmp := p + tmpSuffix
	f, err := s.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if errors.Is(err, fs.ErrNotExist) {
		// Only the first write needs the directory created; skip the round
		// trip otherwise.
		if err := s.MkdirAll(path.Dir(p)); err != nil {
			return err
		}
		f, err = s.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return s.PosixRename(tmp, p)
}

// readRemote reads a remote file; ok is false when it does not exist.
func readRemote(s *remote.Session, p string) (data []byte, ok bool, err error) {
	f, err := s.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err = io.ReadAll(f)
	return data, err == nil, err
}

type dirCache struct {
	s    *remote.Session
	mu   sync.Mutex
	done map[string]bool
}

func (c *dirCache) ensure(dir string) error {
	c.mu.Lock()
	if c.done == nil {
		c.done = map[string]bool{}
	}
	ok := c.done[dir]
	c.mu.Unlock()
	if ok {
		return nil
	}
	if err := c.s.MkdirAll(dir); err != nil {
		return wrap("create remote directory", dir, err)
	}
	c.mu.Lock()
	c.done[dir] = true
	c.mu.Unlock()
	return nil
}

func wrap(what, p string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s %s: %v", what, p, err)
}
