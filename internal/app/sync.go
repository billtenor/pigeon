package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/billtenor/pigeon/internal/binding"
	"github.com/billtenor/pigeon/internal/cli"
	"github.com/billtenor/pigeon/internal/fileset"
	"github.com/billtenor/pigeon/internal/manifest"
	"github.com/billtenor/pigeon/internal/remote"
)

func remoteManifestPath(b *binding.Binding) string {
	return path.Join(b.Dir, binding.StateDir, "manifest")
}

func readManifest(b *binding.Binding, s *remote.Session) (*manifest.Manifest, error) {
	data, ok, err := readRemote(s, remoteManifestPath(b))
	if err != nil {
		return nil, fmt.Errorf("read remote manifest: %v", err)
	}
	if !ok {
		return manifest.New(), nil
	}
	m, err := manifest.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse remote manifest: %v", err)
	}
	return m, nil
}

func saveManifest(b *binding.Binding, s *remote.Session, m *manifest.Manifest) error {
	data, err := m.Marshal()
	if err != nil {
		return err
	}
	if err := writeRemote(s, remoteManifestPath(b), data); err != nil {
		return fmt.Errorf("write remote manifest: %v", err)
	}
	if err := os.WriteFile(binding.ManifestCache(b.Root), data, 0o644); err != nil {
		return fmt.Errorf("write local manifest cache: %v", err)
	}
	return nil
}

// push makes the remote directory match the local files that changed since
// the last push, and deletes remote files that were deleted locally.
func push(b *binding.Binding, maxSize int64) error {
	local, err := fileset.Local(b.Root)
	if err != nil {
		return err
	}
	h := remote.Host{Alias: b.SSH}
	if err := h.EnsureMaster(); err != nil {
		return err
	}
	s, err := h.SFTP()
	if err != nil {
		return err
	}
	defer s.Close()
	m, err := readManifest(b, s)
	if err != nil {
		return err
	}
	changed, deleted := manifest.Diff(local, m)
	if err := checkSize("push", changed, maxSize); err != nil {
		return err
	}
	if err := upload(b, s, changed); err != nil {
		return err
	}
	if err := removeRemote(b, s, deleted); err != nil {
		return err
	}
	if err := saveManifest(b, s, manifest.FromFiles(local, time.Now().Unix())); err != nil {
		return err
	}
	info("pushed %d files (%s), deleted %d", len(changed), cli.FormatSize(total(changed)), len(deleted))
	return nil
}

// pull brings remote changes home. Without paths it pulls the non-ignored
// files that changed remotely since the last push and deletes local files
// that were deleted remotely. With paths it copies those files or
// directories as they are on the remote side, ignored or not.
func pull(b *binding.Binding, cwd string, paths []string, maxSize int64) error {
	h := remote.Host{Alias: b.SSH}
	if err := h.EnsureMaster(); err != nil {
		return err
	}
	s, err := h.SFTP()
	if err != nil {
		return err
	}
	defer s.Close()
	if len(paths) > 0 {
		return pullPaths(b, s, cwd, paths, maxSize)
	}

	m, err := readManifest(b, s)
	if err != nil {
		return err
	}
	remoteFiles, err := listRemote(b, s)
	if err != nil {
		return err
	}
	changed, deleted := manifest.Diff(remoteFiles, m)
	if err := checkSize("pull", changed, maxSize); err != nil {
		return err
	}
	if err := download(b, s, changed); err != nil {
		return err
	}
	if err := removeLocal(b.Root, deleted); err != nil {
		return err
	}
	if len(changed) > 0 || len(deleted) > 0 {
		for _, f := range changed {
			m.Files[f.Path] = manifest.EntryOf(f)
		}
		for _, p := range deleted {
			delete(m.Files, p)
		}
		if err := saveManifest(b, s, m); err != nil {
			return err
		}
	}
	info("pulled %d files (%s), deleted %d", len(changed), cli.FormatSize(total(changed)), len(deleted))
	return nil
}

func pullPaths(b *binding.Binding, s *remote.Session, cwd string, paths []string, maxSize int64) error {
	var files []fileset.File
	for _, p := range paths {
		rel, err := fileset.Rel(b.Root, cwd, p)
		if err != nil {
			return err
		}
		found, err := walkRemote(b, s, rel)
		if err != nil {
			return err
		}
		files = append(files, found...)
	}
	var changed []fileset.File
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		lf, ok, err := fileset.Stat(b.Root, f.Path)
		if err != nil {
			return err
		}
		if !ok || !manifest.Same(manifest.EntryOf(lf), f) {
			changed = append(changed, f)
		}
	}
	if err := checkSize("pull", changed, maxSize); err != nil {
		return err
	}
	if err := download(b, s, changed); err != nil {
		return err
	}
	info("pulled %d files (%s)", len(changed), cli.FormatSize(total(changed)))
	return nil
}

// walkRemote lists every file under the remote counterpart of rel.
func walkRemote(b *binding.Binding, s *remote.Session, rel string) ([]fileset.File, error) {
	root := path.Join(b.Dir, rel)
	fi, err := s.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("remote has no %s", rel)
	}
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		f, ok := remoteFile(rel, fi)
		if !ok {
			return nil, fmt.Errorf("remote %s is not a regular file, symlink or directory", rel)
		}
		return []fileset.File{f}, nil
	}
	var files []fileset.File
	w := s.Walk(root)
	for w.Step() {
		if w.Err() != nil {
			return nil, w.Err()
		}
		if w.Path() == root {
			continue
		}
		r := strings.TrimPrefix(w.Path(), b.Dir+"/")
		if w.Stat().IsDir() {
			if fileset.Skipped(path.Base(r)) {
				w.SkipDir()
			}
			continue
		}
		if f, ok := remoteFile(r, w.Stat()); ok {
			files = append(files, f)
		}
	}
	return files, nil
}

// listRemote lists the remote files that local gitignore rules do not
// ignore, one directory level at a time; ignored directories are not entered.
func listRemote(b *binding.Binding, s *remote.Session) ([]fileset.File, error) {
	var (
		files []fileset.File
		level = []string{""}
	)
	for len(level) > 0 {
		type entry struct {
			rel string
			fi  fs.FileInfo
		}
		var (
			mu      sync.Mutex
			entries []entry
			g       errgroup.Group
		)
		g.SetLimit(workers)
		for _, dir := range level {
			g.Go(func() error {
				infos, err := s.ReadDir(path.Join(b.Dir, dir))
				if err != nil {
					return wrap("list remote", path.Join(b.Dir, dir), err)
				}
				mu.Lock()
				defer mu.Unlock()
				for _, fi := range infos {
					if fileset.Skipped(fi.Name()) || strings.HasSuffix(fi.Name(), tmpSuffix) {
						continue
					}
					entries = append(entries, entry{path.Join(dir, fi.Name()), fi})
				}
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return nil, err
		}
		var candidates []string
		for _, e := range entries {
			if e.fi.IsDir() {
				candidates = append(candidates, e.rel+"/")
			} else {
				candidates = append(candidates, e.rel)
			}
		}
		ignored, err := fileset.Ignored(b.Root, candidates)
		if err != nil {
			return nil, err
		}
		level = nil
		for _, e := range entries {
			if e.fi.IsDir() {
				if !ignored[e.rel+"/"] {
					level = append(level, e.rel)
				}
				continue
			}
			if ignored[e.rel] {
				continue
			}
			if f, ok := remoteFile(e.rel, e.fi); ok {
				files = append(files, f)
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func remoteFile(rel string, fi fs.FileInfo) (fileset.File, bool) {
	if !fi.Mode().IsRegular() && fi.Mode()&fs.ModeSymlink == 0 {
		return fileset.File{}, false
	}
	return fileset.File{Path: rel, Size: fi.Size(), Mtime: fi.ModTime().Unix(), Mode: fi.Mode()}, true
}

func total(files []fileset.File) int64 {
	var n int64
	for _, f := range files {
		n += f.Size
	}
	return n
}

// checkSize refuses a transfer over the cap and names the biggest items.
func checkSize(op string, files []fileset.File, maxSize int64) error {
	sum := total(files)
	if sum <= maxSize {
		return nil
	}
	tops := map[string]int64{}
	for _, f := range files {
		top, _, isDir := strings.Cut(f.Path, "/")
		if isDir {
			top += "/"
		}
		tops[top] += f.Size
	}
	type item struct {
		name string
		size int64
	}
	var dirs, biggest []item
	for k, v := range tops {
		dirs = append(dirs, item{k, v})
	}
	for _, f := range files {
		biggest = append(biggest, item{f.Path, f.Size})
	}
	bySize := func(xs []item) {
		sort.Slice(xs, func(i, j int) bool {
			if xs[i].size != xs[j].size {
				return xs[i].size > xs[j].size
			}
			return xs[i].name < xs[j].name
		})
	}
	bySize(dirs)
	bySize(biggest)
	var sb strings.Builder
	fmt.Fprintf(&sb, "this %s would transfer %s in %d files, over the %s limit.\nLargest top-level entries:\n",
		op, cli.FormatSize(sum), len(files), cli.FormatSize(maxSize))
	for _, it := range dirs[:min(5, len(dirs))] {
		fmt.Fprintf(&sb, "  %8s  %s\n", cli.FormatSize(it.size), it.name)
	}
	sb.WriteString("Largest files:\n")
	for _, it := range biggest[:min(5, len(biggest))] {
		fmt.Fprintf(&sb, "  %8s  %s\n", cli.FormatSize(it.size), it.name)
	}
	fmt.Fprintf(&sb, "Add what should not be synced to .gitignore, or pass --max-size %dM to allow it this time.",
		(sum+(1<<20)-1)>>20)
	return errors.New(sb.String())
}
