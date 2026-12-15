// Package remote talks to the target machine through the system ssh client:
// remote commands, an SFTP session and rsync all share one ControlMaster
// connection.
package remote

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/pkg/sftp"
)

// Host is an ssh destination, normally a ~/.ssh/config alias.
type Host struct {
	Alias string
}

// options returns the ssh options pigeon always passes. master is the
// ControlMaster value: "auto" only when establishing the shared connection,
// "no" for everything else so that no later ssh process turns into a
// background master holding our pipes open.
func options(master string) []string {
	return []string{
		"-o", "ControlMaster=" + master,
		"-o", "ControlPath=~/.ssh/cm-%C",
		"-o", "ControlPersist=10m",
		"-o", "BatchMode=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
	}
}

// SSHCommand is the ssh invocation (without host) that rsync should use.
func SSHCommand() string {
	return "ssh " + strings.Join(options("no"), " ")
}

// EnsureMaster makes sure a shared connection to h is up, starting one if
// needed. Its error carries ssh's own message.
func (h Host) EnsureMaster() error {
	check := exec.Command("ssh", append(options("no"), "-O", "check", h.Alias)...)
	if check.Run() == nil {
		return nil
	}
	// The master daemonizes and inherits stderr, so capture it in a file
	// rather than a pipe that would stay open for ControlPersist.
	errf, err := os.CreateTemp("", "pigeon-ssh-*")
	if err != nil {
		return err
	}
	defer os.Remove(errf.Name())
	defer errf.Close()
	cmd := exec.Command("ssh", append(options("auto"), h.Alias, "exit 0")...)
	cmd.Stderr = errf
	if err := cmd.Run(); err != nil {
		msg, _ := os.ReadFile(errf.Name())
		return fmt.Errorf("cannot connect to %s: %s", h.Alias, firstLine(string(msg), err))
	}
	return nil
}

func firstLine(s string, fallback error) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback.Error()
	}
	return strings.ReplaceAll(s, "\n", "; ")
}

// Command returns an ssh command that runs script with the remote user's
// shell. The caller wires stdio and runs it.
func (h Host) Command(script string) *exec.Cmd {
	return exec.Command("ssh", append(options("no"), h.Alias, script)...)
}

// Output runs a POSIX sh script remotely and returns its stdout.
func (h Host) Output(script string) (string, error) {
	cmd := h.Command("exec /bin/sh -c " + Quote(script))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("remote command failed: %s", firstLine(stderr.String(), err))
	}
	return string(out), nil
}

// HasCommand reports whether name is on the remote non-login PATH, the one
// rsync's server side is started with.
func (h Host) HasCommand(name string) bool {
	cmd := h.Command("command -v " + Quote(name))
	return cmd.Run() == nil
}

// SFTP opens an SFTP session over the shared connection.
func (h Host) SFTP() (*Session, error) {
	cmd := exec.Command("ssh", append(options("no"), "-s", h.Alias, "sftp")...)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c, err := sftp.NewClientPipe(out, in,
		sftp.UseConcurrentWrites(true),
		sftp.UseConcurrentReads(true),
		sftp.MaxConcurrentRequestsPerFile(64),
	)
	if err != nil {
		in.Close()
		cmd.Wait()
		return nil, fmt.Errorf("start sftp on %s: %v", h.Alias, err)
	}
	return &Session{Client: c, cmd: cmd}, nil
}

// Session is an SFTP client together with its ssh process.
type Session struct {
	*sftp.Client
	cmd *exec.Cmd
}

// Close ends the session. ssh exits on its own once its stdin closes; it is
// reaped in the background so callers do not wait a round trip for it.
func (s *Session) Close() error {
	err := s.Client.Close()
	go s.cmd.Wait()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Quote quotes s for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// QuoteArgs quotes every element and joins them with spaces.
func QuoteArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = Quote(a)
	}
	return strings.Join(q, " ")
}
