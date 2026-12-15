package manifest

import (
	"io/fs"
	"reflect"
	"testing"

	"github.com/billtenor/pigeon/internal/fileset"
)

func file(p string, size, mtime int64) fileset.File {
	return fileset.File{Path: p, Size: size, Mtime: mtime}
}

func TestDiff(t *testing.T) {
	link := fileset.File{Path: "l", Size: 3, Mtime: 1, Mode: fs.ModeSymlink, Link: "abc"}
	m := FromFiles([]fileset.File{file("same", 1, 10), file("size", 1, 10), file("time", 1, 10), file("gone", 1, 10), link}, 99)

	data, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	m, err = Parse(data)
	if err != nil || m.PushedAt != 99 {
		t.Fatalf("round trip: %+v, %v", m, err)
	}

	linkTouched := link
	linkTouched.Mtime = 50 // link mtimes are not compared
	now := []fileset.File{file("same", 1, 10), file("size", 2, 10), file("time", 1, 11), file("new", 5, 1), linkTouched}
	changed, deleted := Diff(now, m)
	var cp []string
	for _, f := range changed {
		cp = append(cp, f.Path)
	}
	if !reflect.DeepEqual(cp, []string{"size", "time", "new"}) {
		t.Errorf("changed = %v", cp)
	}
	if !reflect.DeepEqual(deleted, []string{"gone"}) {
		t.Errorf("deleted = %v", deleted)
	}

	// Within the same second, nanoseconds decide for local files; remote
	// files (no nanoseconds) compare by seconds.
	ns := fileset.File{Path: "f", Size: 1, Mtime: 10, MtimeNs: 10_000_000_001}
	e := EntryOf(fileset.File{Path: "f", Size: 1, Mtime: 10, MtimeNs: 10_000_000_002})
	if Same(e, ns) {
		t.Error("same-second local edit not detected")
	}
	if !Same(e, file("f", 1, 10)) {
		t.Error("remote file with equal seconds reported as changed")
	}

	// A regular file replacing a link (same size) is a change.
	if Same(EntryOf(link), file("l", 3, 1)) {
		t.Error("link vs regular file compared equal")
	}
}

func TestParseEmpty(t *testing.T) {
	m, err := Parse([]byte(`{}`))
	if err != nil || m.Files == nil {
		t.Fatalf("Parse({}) = %+v, %v", m, err)
	}
}
