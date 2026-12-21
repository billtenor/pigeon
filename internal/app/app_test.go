package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/billtenor/pigeon"
	"github.com/billtenor/pigeon/internal/fileset"
)

// runLocal runs a script built by buildScript the way sshd would: through
// the user's shell with -c.
func runLocal(t *testing.T, script string) (stdout string, code int) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Env = append(os.Environ(), "SHELL=/bin/sh")
	out, err := cmd.Output()
	code, err = exitCode(err)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

func TestBuildScript(t *testing.T) {
	dir := t.TempDir()
	recDir := filepath.Join(dir, ".pigeon", "run")
	rec := filepath.Join(recDir, "abc")
	work := filepath.Join(dir, "sub dir")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}

	argv := []string{"sh", "-c", `pwd; printf '%s|' "$@"; cat "$0"; exit 7`, rec, "a b", "it's"}
	out, code := runLocal(t, buildScript(work, rec, recDir, argv, argv))
	if code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
	lines := strings.SplitN(out, "\n", 2)
	if lines[0] != work {
		t.Fatalf("pwd = %q, want %q", lines[0], work)
	}
	// While running, the record holds the pid, start time and command.
	if !strings.HasPrefix(lines[1], "a b|it's|") {
		t.Fatalf("args = %q", lines[1])
	}
	recLines := strings.Split(strings.TrimPrefix(lines[1], "a b|it's|"), "\n")
	if len(recLines) < 3 || recLines[0] == "" || !strings.Contains(recLines[2], "'sh' '-c'") {
		t.Fatalf("record = %q", recLines)
	}
	if _, err := os.Stat(rec); !os.IsNotExist(err) {
		t.Fatalf("record not removed after exit: %v", err)
	}

	// A missing directory fails like cd does, without running the command.
	out, code = runLocal(t, buildScript(filepath.Join(dir, "missing"), rec, recDir, []string{"echo", "ran"}, nil))
	if code == 0 || strings.Contains(out, "ran") {
		t.Fatalf("missing dir: code %d, out %q", code, out)
	}
}

func TestCheckSize(t *testing.T) {
	files := []fileset.File{
		{Path: "tmp/big.bin", Size: 40 << 20},
		{Path: "tmp/other.bin", Size: 15 << 20},
		{Path: "src/a.go", Size: 1 << 10},
		{Path: "README.md", Size: 10},
	}
	if err := checkSize("push", files, 100<<20); err != nil {
		t.Fatalf("under the limit: %v", err)
	}
	err := checkSize("push", files, 50<<20)
	if err == nil {
		t.Fatal("over the limit: no error")
	}
	msg := err.Error()
	for _, want := range []string{"55.0M in 4 files", "55.0M  tmp/", "40.0M  tmp/big.bin", "--max-size 56M"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
}

func TestInstallSkill(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")
	for i := 0; i < 2; i++ { // second run replaces the first copy
		if err := installSkill(dir); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(dir, "pigeon", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(pigeon.Skill) || !strings.HasPrefix(string(got), "---\nname: pigeon\n") {
		t.Fatalf("installed skill does not match the embedded one")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "pigeon"))
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}
