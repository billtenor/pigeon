package binding

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFindRemove(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(sub); !errors.Is(err, ErrNotBound) {
		t.Fatalf("Find before bind: %v", err)
	}
	if err := os.WriteFile(ManifestCache(root), nil, 0o644); err == nil {
		t.Fatal("expected no state dir yet")
	}
	c := Config{SSH: "box", Dir: "/srv/x y", Rsync: true}
	if err := Write(root, c); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ManifestCache(root), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := Find(sub)
	if err != nil {
		t.Fatal(err)
	}
	if b.Root != root || b.Config != c {
		t.Fatalf("Find = %+v", b)
	}
	gi, _ := os.ReadFile(filepath.Join(root, StateDir, ".gitignore"))
	if string(gi) != "*\n" {
		t.Fatalf(".gitignore = %q", gi)
	}

	// Rebinding drops the manifest cache.
	if err := Write(root, Config{SSH: "other", Dir: "/d"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ManifestCache(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("manifest cache survived rebind: %v", err)
	}

	// The nearest binding wins.
	if err := Write(sub, Config{SSH: "inner", Dir: "/i"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := Find(sub); b.Root != sub || b.SSH != "inner" {
		t.Fatalf("nested Find = %+v", b)
	}

	if err := Remove(sub); err != nil {
		t.Fatal(err)
	}
	if b, _ := Find(sub); b.Root != root {
		t.Fatalf("after Remove, Find = %+v", b)
	}
}
