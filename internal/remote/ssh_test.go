package remote

import (
	"os/exec"
	"testing"
)

func TestQuoteRoundTrip(t *testing.T) {
	args := []string{"plain", "with space", "it's", `"dq"`, "$HOME", "`x`", "a\nb", "", "*", `back\slash`}
	out, err := exec.Command("sh", "-c", `for a in `+QuoteArgs(args)+`; do printf '%s\0' "$a"; done`).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	for _, a := range args {
		want += a + "\x00"
	}
	if string(out) != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}
