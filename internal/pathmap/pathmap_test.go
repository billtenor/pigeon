package pathmap

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	got := Args([]string{"/l/root", "/l/root/a.go", "/l/rootx", "x/l/root", "--f=/l/root/a"}, "/l/root", "/r/dir")
	want := []string{"/r/dir", "/r/dir/a.go", "/l/rootx", "x/l/root", "--f=/l/root/a"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Args = %q", got)
	}
}

func TestWriterAllSplits(t *testing.T) {
	const from, to = "/home/gamer/pigeon/p", "/home/dev/ws/p"
	input := "error at /home/gamer/pigeon/p/src/a.go:3\n/home/gamer/pigeon/p\nno /home/gamer/x match, tail /home/gamer/pig"
	want := strings.ReplaceAll(input, from, to)
	// Split the input at every pair of positions.
	for i := 0; i <= len(input); i++ {
		for j := i; j <= len(input); j++ {
			var buf bytes.Buffer
			w := NewWriter(&buf, from, to)
			for _, part := range []string{input[:i], input[i:j], input[j:]} {
				if n, err := w.Write([]byte(part)); err != nil || n != len(part) {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			if err := w.Flush(); err != nil {
				t.Fatal(err)
			}
			if buf.String() != want {
				t.Fatalf("split %d,%d:\n got %q\nwant %q", i, j, buf.String(), want)
			}
		}
	}
}

func TestWriterOverlappingPrefix(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, "aab", "X")
	for _, c := range "aaaab-aa" {
		w.Write([]byte(string(c)))
	}
	w.Flush()
	if buf.String() != "aaX-aa" {
		t.Fatalf("got %q", buf.String())
	}
}
