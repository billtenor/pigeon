//go:build integration

// Integration tests run the pigeon binary against real ssh targets.
//
// PIGEON_TEST_HOSTS lists ssh aliases and the transfer each should get, e.g.
// "pigeon-rsync=rsync,pigeon-sftp=sftp". The targets need only sshd and a
// login shell whose profile puts pigeon-it-tool on PATH (see test/sshd).
package integration

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "pigeon-it-bin")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "pigeon")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/pigeon")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type result struct {
	stdout, stderr string
	code           int
}

type env struct {
	t    *testing.T
	root string
}

func (e *env) pigeonIn(dir, stdin string, args ...string) result {
	e.t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PWD="+dir)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatalf("pigeon %q: %v", args, err)
	}
	return result{out.String(), errb.String(), code}
}

func (e *env) pigeon(args ...string) result {
	e.t.Helper()
	return e.pigeonIn(e.root, "", args...)
}

// ok runs pigeon and fails the test unless it exits 0.
func (e *env) ok(args ...string) string {
	e.t.Helper()
	r := e.pigeon(args...)
	if r.code != 0 {
		e.t.Fatalf("pigeon %q exited %d\nstdout: %s\nstderr: %s", args, r.code, r.stdout, r.stderr)
	}
	return r.stdout
}

func (e *env) write(rel, content string) {
	e.t.Helper()
	p := filepath.Join(e.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) read(rel string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(rel)))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *env) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(e.root, filepath.FromSlash(rel)))
	return err == nil
}

func hosts(t *testing.T) map[string]string {
	spec := os.Getenv("PIGEON_TEST_HOSTS")
	if spec == "" {
		t.Skip("PIGEON_TEST_HOSTS not set")
	}
	hs := map[string]string{}
	for _, item := range strings.Split(spec, ",") {
		alias, transfer, _ := strings.Cut(item, "=")
		hs[alias] = transfer
	}
	return hs
}

func TestPigeon(t *testing.T) {
	for alias, transfer := range hosts(t) {
		t.Run(alias, func(t *testing.T) { testHost(t, alias, transfer) })
	}
}

func testHost(t *testing.T, alias, transfer string) {
	root := t.TempDir()
	e := &env{t: t, root: root}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	e.write(".gitignore", "node_modules/\n*.log\n")
	e.write("src/a.txt", "one\n")
	e.write("src/gone.txt", "bye\n")
	e.write("debug.log", "ignored\n")
	e.write("node_modules/x/index.js", "ignored\n")

	// Commands before binding fail with 125.
	if r := e.pigeon("ls"); r.code != 125 || !strings.Contains(r.stderr, "[pigeon] no binding") {
		t.Fatalf("unbound: %+v", r)
	}

	id := make([]byte, 4)
	rand.Read(id)
	remoteDir := "pigeon-it/" + hex.EncodeToString(id)
	r := e.pigeon("--bind", alias+":~/"+remoteDir)
	if r.code != 0 || !strings.Contains(r.stderr, "transfer: "+transfer) {
		t.Fatalf("bind: %+v", r)
	}
	defer func() { e.t = t; e.pigeon("--destroy") }()

	t.Run("push and run", func(t *testing.T) {
		e.t = t
		r := e.pigeon("--push", "ls", "-a")
		if r.code != 0 || !strings.Contains(r.stdout, "src") || strings.Contains(r.stdout, "debug.log") || strings.Contains(r.stdout, "node_modules") {
			t.Fatalf("push+ls: %+v", r)
		}
	})

	t.Run("argv is passed as is", func(t *testing.T) {
		e.t = t
		args := []string{"with space", "it's", `"dq"`, "$HOME", "*", "a\nb", ""}
		out := e.ok(append([]string{"sh", "-c", `printf '%s\0' "$@"`, "sh"}, args...)...)
		if out != strings.Join(args, "\x00")+"\x00" {
			t.Fatalf("argv round trip: %q", out)
		}
	})

	t.Run("exit code, stdout and stderr", func(t *testing.T) {
		e.t = t
		r := e.pigeon("sh", "-c", "echo out; echo err >&2; exit 42")
		if r.code != 42 || r.stdout != "out\n" || r.stderr != "err\n" {
			t.Fatalf("got %+v", r)
		}
	})

	t.Run("stdin", func(t *testing.T) {
		e.t = t
		r := e.pigeonIn(root, "piped input\n", "cat")
		if r.code != 0 || r.stdout != "piped input\n" {
			t.Fatalf("got %+v", r)
		}
	})

	t.Run("login shell profile", func(t *testing.T) {
		e.t = t
		if out := e.ok("pigeon-it-tool"); out != "login-path-ok\n" {
			t.Fatalf("got %q", out)
		}
	})

	t.Run("subdirectory and path mapping", func(t *testing.T) {
		e.t = t
		src := filepath.Join(root, "src")
		r := e.pigeonIn(src, "", "pwd")
		if r.code != 0 || r.stdout != src+"\n" {
			t.Fatalf("pwd in src: %+v", r)
		}
		r = e.pigeonIn(src, "", "cat", filepath.Join(src, "a.txt"))
		if r.code != 0 || r.stdout != "one\n" {
			t.Fatalf("absolute local path argument: %+v", r)
		}
		// A directory that was never pushed fails like cd does, not with 125.
		if err := os.Mkdir(filepath.Join(root, "newdir"), 0o755); err != nil {
			t.Fatal(err)
		}
		r = e.pigeonIn(filepath.Join(root, "newdir"), "", "echo", "ran")
		if r.code == 0 || r.code == 125 || strings.Contains(r.stdout, "ran") {
			t.Fatalf("missing remote dir: %+v", r)
		}
	})

	t.Run("push changes and deletions", func(t *testing.T) {
		e.t = t
		e.write("src/a.txt", "two\n")
		e.write("src/new.txt", "new\n")
		os.Remove(filepath.Join(root, "src/gone.txt"))
		if err := os.Symlink("a.txt", filepath.Join(root, "src/link")); err != nil {
			t.Fatal(err)
		}
		if st := e.ok("--status"); !strings.Contains(st, "unpushed:   3 changed or new, 1 deleted") {
			t.Fatalf("status before push:\n%s", st)
		}
		e.ok("--push")
		out := e.ok("sh", "-c", "cat src/a.txt src/new.txt src/link; ls src")
		if out != "two\nnew\ntwo\na.txt\nlink\nnew.txt\n" {
			t.Fatalf("remote after push: %q", out)
		}
		if st := e.ok("--status"); !strings.Contains(st, "unpushed:   nothing") {
			t.Fatalf("status after push:\n%s", st)
		}
	})

	t.Run("pull", func(t *testing.T) {
		e.t = t
		e.ok("sh", "-c", "echo remote > src/a.txt; echo gen > gen.txt; rm src/new.txt; mkdir -p dist; echo built > dist/out.log")
		e.ok("--pull")
		if e.read("src/a.txt") != "remote\n" || e.read("gen.txt") != "gen\n" || e.exists("src/new.txt") || e.exists("dist/out.log") {
			t.Fatalf("after pull: a=%q gen=%v new=%v dist=%v", e.read("src/a.txt"), e.exists("gen.txt"), e.exists("src/new.txt"), e.exists("dist/out.log"))
		}
		// Pulled files are not pushed back.
		if st := e.ok("--status"); !strings.Contains(st, "unpushed:   nothing") {
			t.Fatalf("status after pull:\n%s", st)
		}
		// Ignored files come back only when named.
		e.ok("--pull", "dist")
		if e.read("dist/out.log") != "built\n" {
			t.Fatal("pull dist")
		}
		if r := e.pigeon("--pull", "no/such/path"); r.code != 125 {
			t.Fatalf("pull missing path: %+v", r)
		}
	})

	t.Run("size cap", func(t *testing.T) {
		e.t = t
		e.write("big.bin", strings.Repeat("x", 2<<20))
		r := e.pigeon("--push", "--max-size", "1M")
		if r.code != 125 || !strings.Contains(r.stderr, "big.bin") || !strings.Contains(r.stderr, "--max-size 2M") {
			t.Fatalf("over cap: %+v", r)
		}
		e.ok("--push", "--max-size", "3M")
	})

	t.Run("interrupt stops the remote command", func(t *testing.T) {
		e.t = t
		cmd := exec.Command(binary, "sh", "-c", "sleep 271 & sleep 272; wait")
		cmd.Dir = root
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for !strings.Contains(e.ok("--status"), "running") {
			if time.Now().After(deadline) {
				t.Fatal("command never showed up in --status")
			}
			time.Sleep(500 * time.Millisecond)
		}
		cmd.Process.Signal(syscall.SIGINT)
		err := cmd.Wait()
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 130 {
			t.Fatalf("interrupted pigeon: %v", err)
		}
		if out := e.ok("sh", "-c", "ps -o args | grep 'sleep 27[12]' || true"); out != "" {
			t.Fatalf("left behind: %q", out)
		}
		if st := e.ok("--status"); !strings.Contains(st, "commands:   none") {
			t.Fatalf("record left behind:\n%s", st)
		}
	})

	t.Run("destroy", func(t *testing.T) {
		e.t = t
		e.ok("--destroy")
		if e.exists(".pigeon") {
			t.Fatal("local binding left behind")
		}
		check := exec.Command("ssh", alias, "test ! -e ~/"+remoteDir)
		if out, err := check.CombinedOutput(); err != nil {
			t.Fatalf("remote directory left behind: %v %s", err, out)
		}
	})
}
