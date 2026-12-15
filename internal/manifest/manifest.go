// Package manifest records what the last push sent, so pigeon knows which
// remote files it owns (to delete them when they are deleted locally) and
// which remote files changed since (to pull them back).
package manifest

import (
	"encoding/json"
	"sort"

	"github.com/billtenor/pigeon/internal/fileset"
)

// Entry is the metadata of one pushed file.
type Entry struct {
	Size    int64 `json:"s"`
	Mtime   int64 `json:"m"`           // unix seconds
	MtimeNs int64 `json:"n,omitempty"` // unix nanoseconds, when known
	Link    bool  `json:"l,omitempty"`
}

// Manifest maps slash paths relative to the sync root to their metadata.
type Manifest struct {
	PushedAt int64            `json:"pushed_at"`
	Files    map[string]Entry `json:"files"`
}

// New returns an empty manifest.
func New() *Manifest { return &Manifest{Files: map[string]Entry{}} }

// Parse decodes a manifest.
func Parse(data []byte) (*Manifest, error) {
	m := New()
	if err := json.Unmarshal(data, m); err != nil {
		return nil, err
	}
	if m.Files == nil {
		m.Files = map[string]Entry{}
	}
	return m, nil
}

// Marshal encodes a manifest.
func (m *Manifest) Marshal() ([]byte, error) { return json.Marshal(m) }

// EntryOf returns the manifest entry describing f.
func EntryOf(f fileset.File) Entry {
	return Entry{Size: f.Size, Mtime: f.Mtime, MtimeNs: f.MtimeNs, Link: f.IsLink()}
}

// FromFiles builds a manifest of files.
func FromFiles(files []fileset.File, pushedAt int64) *Manifest {
	m := New()
	m.PushedAt = pushedAt
	for _, f := range files {
		m.Files[f.Path] = EntryOf(f)
	}
	return m
}

// Same reports whether f still matches e. Mtimes compare in nanoseconds when
// both sides know them (local files), so an edit within the same second that
// keeps the size is still a change; remote files only have seconds. Symlink
// mtimes cannot be set over SFTP, so links compare by size (the target
// length) only.
func Same(e Entry, f fileset.File) bool {
	if e.Link != f.IsLink() || e.Size != f.Size {
		return false
	}
	if e.Link {
		return true
	}
	if e.MtimeNs != 0 && f.MtimeNs != 0 {
		return e.MtimeNs == f.MtimeNs
	}
	return e.Mtime == f.Mtime
}

// Diff compares current files against m: changed are files that are new or
// differ from their entry; deleted are entries with no current file.
func Diff(files []fileset.File, m *Manifest) (changed []fileset.File, deleted []string) {
	present := make(map[string]bool, len(files))
	for _, f := range files {
		present[f.Path] = true
		if e, ok := m.Files[f.Path]; !ok || !Same(e, f) {
			changed = append(changed, f)
		}
	}
	for p := range m.Files {
		if !present[p] {
			deleted = append(deleted, p)
		}
	}
	sort.Strings(deleted)
	return changed, deleted
}
