// Package pathmap translates paths between the local sync root and the remote
// directory.
package pathmap

import (
	"bytes"
	"io"
	"strings"
)

// Args replaces the prefix from with to in every argument that is from itself
// or starts with from + "/". Other arguments are left alone.
func Args(args []string, from, to string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == from || strings.HasPrefix(a, from+"/") {
			a = to + a[len(from):]
		}
		out[i] = a
	}
	return out
}

// Writer replaces every occurrence of a byte sequence in a stream. A match may
// span several Write calls: bytes that could start a match are held back
// until the next Write or Flush.
type Writer struct {
	w        io.Writer
	from, to []byte
	pending  []byte
}

// NewWriter returns a Writer that writes to w with from replaced by to.
func NewWriter(w io.Writer, from, to string) *Writer {
	return &Writer{w: w, from: []byte(from), to: []byte(to)}
}

func (r *Writer) Write(p []byte) (int, error) {
	if len(r.from) == 0 {
		return r.w.Write(p)
	}
	data := append(r.pending, p...)
	var out []byte
	for {
		i := bytes.Index(data, r.from)
		if i < 0 {
			break
		}
		out = append(out, data[:i]...)
		out = append(out, r.to...)
		data = data[i+len(r.from):]
	}
	keep := partialSuffix(data, r.from)
	out = append(out, data[:len(data)-keep]...)
	r.pending = append([]byte(nil), data[len(data)-keep:]...)
	if len(out) > 0 {
		if _, err := r.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush writes any held-back bytes.
func (r *Writer) Flush() error {
	if len(r.pending) == 0 {
		return nil
	}
	_, err := r.w.Write(r.pending)
	r.pending = nil
	return err
}

// partialSuffix returns the length of the longest suffix of data that is a
// proper prefix of pat.
func partialSuffix(data, pat []byte) int {
	n := len(pat) - 1
	if n > len(data) {
		n = len(data)
	}
	for k := n; k > 0; k-- {
		if bytes.Equal(data[len(data)-k:], pat[:k]) {
			return k
		}
	}
	return 0
}
