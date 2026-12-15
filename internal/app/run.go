package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/billtenor/pigeon/internal/binding"
	"github.com/billtenor/pigeon/internal/fileset"
	"github.com/billtenor/pigeon/internal/pathmap"
	"github.com/billtenor/pigeon/internal/remote"
)

func runDir(b *binding.Binding) string {
	return path.Join(b.Dir, binding.StateDir, "run")
}

// buildScript returns the remote command line for argv run in remote
// directory rcwd. It records the process group in rec while the command runs,
// so an interrupted pigeon can signal it from another connection.
func buildScript(rcwd, rec, recDir string, argv, display []string) string {
	inner := "cd -- " + remote.Quote(rcwd) + " || exit; exec " + remote.QuoteArgs(argv)
	shown := strings.ReplaceAll(remote.QuoteArgs(display), "\n", " ")
	if len(shown) > 300 {
		shown = shown[:300] + "..."
	}
	script := "rec=" + remote.Quote(rec) +
		"; mkdir -p " + remote.Quote(recDir) + " 2>/dev/null" +
		"; { echo $$; date +%s; printf '%s\\n' " + remote.Quote(shown) + "; } >\"$rec\" 2>/dev/null" +
		"; \"${SHELL:-/bin/sh}\" -lc " + remote.Quote(inner) +
		"; rc=$?; rm -f \"$rec\"; exit $rc"
	// exec keeps the PID of the session leader sshd started, so $$ is also
	// the process group of everything the command spawns.
	return "exec /bin/sh -c " + remote.Quote(script)
}

// run executes argv in the remote counterpart of cwd and returns its exit
// code. stdout and stderr stream back with remote paths mapped to local ones.
func run(b *binding.Binding, cwd string, argv []string) (int, error) {
	rel, err := fileset.Rel(b.Root, cwd, ".")
	if err != nil {
		return 0, err
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return 0, err
	}
	rec := path.Join(runDir(b), hex.EncodeToString(id))
	script := buildScript(path.Join(b.Dir, rel), rec, runDir(b), pathmap.Args(argv, b.Root, b.Dir), argv)

	h := remote.Host{Alias: b.SSH}
	if err := h.EnsureMaster(); err != nil {
		return 0, err
	}
	stdout := pathmap.NewWriter(os.Stdout, b.Dir, b.Root)
	stderr := pathmap.NewWriter(os.Stderr, b.Dir, b.Root)
	cmd := h.Command(script)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		stdout.Flush()
		stderr.Flush()
		return exitCode(err)
	case sig := <-sigs:
		killRemote(h, rec)
		_ = cmd.Process.Kill()
		<-done
		stdout.Flush()
		stderr.Flush()
		return 128 + int(sig.(syscall.Signal)), nil
	}
}

// killRemote signals the recorded process group: TERM, then KILL after a few
// seconds, then removes the record.
func killRemote(h remote.Host, rec string) {
	script := "rec=" + remote.Quote(rec) +
		`; pid=$(sed -n 1p "$rec" 2>/dev/null); [ -n "$pid" ] || exit 0` +
		`; kill -TERM -"$pid" 2>/dev/null; i=0` +
		`; while kill -0 -"$pid" 2>/dev/null && [ $i -lt 5 ]; do sleep 1; i=$((i+1)); done` +
		`; kill -KILL -"$pid" 2>/dev/null; rm -f "$rec"`
	done := make(chan struct{})
	go func() {
		_, _ = h.Output(script)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
	}
}

func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return 0, err
}
