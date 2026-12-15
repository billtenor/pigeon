package fileset

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func paths(files []File) []string {
	var ps []string
	for _, f := range files {
		ps = append(ps, f.Path)
	}
	return ps
}

func TestLocalAndIgnored(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	write(t, repo, ".gitignore", "node_modules/\n*.log\n!keep.log\n")
	write(t, repo, "src/a.go", "package a")
	write(t, repo, "src/b.log", "x")
	write(t, repo, "keep.log", "k")
	write(t, repo, "node_modules/x/index.js", "x")
	write(t, repo, ".pigeon/config.toml", "x")
	write(t, repo, "tracked-then-deleted", "x")
	git(t, repo, "add", "tracked-then-deleted")
	if err := os.Remove(filepath.Join(repo, "tracked-then-deleted")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("src/a.go", filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}

	files, err := Local(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "keep.log", "link", "src/a.go"}
	if got := paths(files); !reflect.DeepEqual(got, want) {
		t.Fatalf("Local = %v, want %v", got, want)
	}
	for _, f := range files {
		if f.Path == "link" && (!f.IsLink() || f.Link != "src/a.go" || f.Size != 8) {
			t.Errorf("link = %+v", f)
		}
	}

	// A subdirectory root lists only its own files, relative to itself.
	files, err = Local(filepath.Join(repo, "src"))
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(files); !reflect.DeepEqual(got, []string{"a.go"}) {
		t.Fatalf("Local(src) = %v", got)
	}

	ign, err := Ignored(repo, []string{"node_modules/", "src/", "src/b.log", "keep.log", "new.log"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ign, map[string]bool{"node_modules/": true, "src/b.log": true, "new.log": true}) {
		t.Fatalf("Ignored = %v", ign)
	}
	if ign, err := Ignored(repo, []string{"src/a.go"}); err != nil || len(ign) != 0 {
		t.Fatalf("Ignored(nothing ignored) = %v, %v", ign, err)
	}
}

func TestRel(t *testing.T) {
	root := "/r/proj"
	for _, c := range []struct{ cwd, p, want string }{
		{"/r/proj", "a/b", "a/b"},
		{"/r/proj/src", "../x", "x"},
		{"/elsewhere", "/r/proj/c/", "c"},
		{"/r/proj", ".", "."},
	} {
		got, err := Rel(root, c.cwd, c.p)
		if err != nil || got != c.want {
			t.Errorf("Rel(%q, %q) = %q, %v; want %q", c.cwd, c.p, got, err, c.want)
		}
	}
	for _, p := range []string{"/r/other", "../x", "/r/proj2/a"} {
		if _, err := Rel(root, "/r/proj", p); err == nil {
			t.Errorf("Rel(%q) succeeded, want error", p)
		}
	}
}
