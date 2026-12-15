// Package fileset lists the files pigeon syncs, using git as the gitignore
// rule engine.
package fileset

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// File is one synced file. Paths are slash-separated and relative to the
// sync root.
type File struct {
	Path  string
	Size  int64
	Mtime int64 // unix seconds
	// MtimeNs is the mtime in unix nanoseconds when known (local files);
	// zero for remote files, whose mtime SFTP reports in whole seconds.
	MtimeNs int64
	Mode    fs.FileMode
	Link    string // symlink target; empty for regular files
}

// IsLink reports whether f is a symbolic link.
func (f File) IsLink() bool { return f.Mode&fs.ModeSymlink != 0 }

// Skipped reports whether a path component is never synced: git's own
// directory and pigeon's state directory.
func Skipped(name string) bool { return name == ".git" || name == ".pigeon" }

// InWorkTree reports whether dir is inside a git work tree.
func InWorkTree(dir string) bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// Local lists the non-ignored regular files and symlinks under root.
func Local(root string) ([]File, error) {
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	seen := map[string]bool{}
	var files []File
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" || seen[p] || hasSkippedComponent(p) {
			continue
		}
		seen[p] = true
		f, ok, err := Stat(root, p)
		if err != nil {
			return nil, err
		}
		if ok {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// Stat describes root/rel. ok is false when it does not exist or is neither a
// regular file nor a symlink.
func Stat(root, rel string) (f File, ok bool, err error) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	fi, err := os.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, false, nil
	}
	if err != nil {
		return File{}, false, err
	}
	f = File{Path: rel, Size: fi.Size(), Mtime: fi.ModTime().Unix(), MtimeNs: fi.ModTime().UnixNano(), Mode: fi.Mode()}
	switch {
	case fi.Mode().IsRegular():
	case fi.Mode()&fs.ModeSymlink != 0:
		if f.Link, err = os.Readlink(full); err != nil {
			return File{}, false, err
		}
		f.Size = int64(len(f.Link))
	default:
		return File{}, false, nil
	}
	return f, true, nil
}

func hasSkippedComponent(p string) bool {
	for _, c := range strings.Split(p, "/") {
		if Skipped(c) {
			return true
		}
	}
	return false
}

// Ignored returns the subset of rels that gitignore rules in root ignore.
// Directory paths must end with "/".
func Ignored(root string, rels []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	if len(rels) == 0 {
		return ignored, nil
	}
	cmd := exec.Command("git", "check-ignore", "-z", "--stdin")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(strings.Join(rels, "\x00") + "\x00")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return ignored, nil // nothing ignored
	}
	if err != nil {
		return nil, fmt.Errorf("git check-ignore: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			ignored[p] = true
		}
	}
	return ignored, nil
}

// Rel converts a local path (absolute, or relative to cwd) to a slash path
// relative to root. It fails when the path is outside root.
func Rel(root, cwd, p string) (string, error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	r, err := filepath.Rel(root, filepath.Clean(p))
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the sync root %s", p, root)
	}
	return path.Clean(filepath.ToSlash(r)), nil
}
