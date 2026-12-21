// Package app implements pigeon's commands.
package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/billtenor/pigeon"
	"github.com/billtenor/pigeon/internal/binding"
	"github.com/billtenor/pigeon/internal/cli"
	"github.com/billtenor/pigeon/internal/fileset"
	"github.com/billtenor/pigeon/internal/manifest"
	"github.com/billtenor/pigeon/internal/remote"
)

// ExitFailure is the exit code for pigeon's own errors.
const ExitFailure = 125

// Main runs pigeon with args (without the program name) and returns the exit
// code.
func Main(args []string) int {
	o, err := cli.Parse(args)
	if err != nil {
		return fail(fmt.Errorf("%v\nRun pigeon --help for usage.", err))
	}
	if o.Help {
		fmt.Print(cli.Usage)
		return 0
	}
	if o.SkillDir != "" {
		return result(installSkill(o.SkillDir))
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	if o.Bind != "" {
		return result(bind(cwd, o.Bind))
	}
	b, err := binding.Find(cwd)
	if errors.Is(err, binding.ErrNotBound) {
		return fail(fmt.Errorf("no binding in %s or its parents; run pigeon --bind <host>:<dir> in the directory to sync", cwd))
	}
	if err != nil {
		return fail(err)
	}
	switch {
	case o.Unbind:
		return result(binding.Remove(b.Root))
	case o.Status:
		return result(status(b))
	case o.Destroy:
		return result(destroy(b))
	case o.Pull:
		return result(pull(b, cwd, o.PullPaths, o.MaxSize))
	}
	if o.Push {
		if err := push(b, o.MaxSize); err != nil {
			return fail(err)
		}
	}
	if len(o.Command) == 0 {
		return 0
	}
	code, err := run(b, cwd, o.Command)
	if err != nil {
		return fail(err)
	}
	return code
}

func result(err error) int {
	if err != nil {
		return fail(err)
	}
	return 0
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "[pigeon] %v\n", err)
	return ExitFailure
}

func info(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[pigeon] "+format+"\n", args...)
}

// bind binds cwd to host:dir.
func bind(cwd, spec string) error {
	host, dir, ok := strings.Cut(spec, ":")
	if !ok || host == "" || dir == "" || strings.HasPrefix(host, "-") {
		return fmt.Errorf("--bind needs <host>:<dir>, e.g. pigeon --bind fastbox:~/pigeon/myproject")
	}
	if !fileset.InWorkTree(cwd) {
		return fmt.Errorf("%s is not inside a git work tree; pigeon uses git's ignore rules to decide what to sync", cwd)
	}
	h := remote.Host{Alias: host}
	if err := h.EnsureMaster(); err != nil {
		return err
	}
	s, err := h.SFTP()
	if err != nil {
		return err
	}
	defer s.Close()
	home, err := s.Getwd()
	if err != nil {
		return fmt.Errorf("remote home directory: %v", err)
	}
	switch {
	case dir == "~":
		dir = home
	case strings.HasPrefix(dir, "~/"):
		dir = path.Join(home, dir[2:])
	case !path.IsAbs(dir):
		dir = path.Join(home, dir)
	}
	if err := s.MkdirAll(dir); err != nil {
		return fmt.Errorf("create remote directory %s: %v", dir, err)
	}
	if real, err := s.RealPath(dir); err == nil {
		dir = real
	}
	_, lerr := exec.LookPath("rsync")
	useRsync := lerr == nil && h.HasCommand("rsync")
	if err := binding.Write(cwd, binding.Config{SSH: host, Dir: dir, Rsync: useRsync}); err != nil {
		return err
	}
	info("bound %s to %s:%s (transfer: %s)", cwd, host, dir, transport(useRsync))
	return nil
}

func transport(rsync bool) string {
	if rsync {
		return "rsync"
	}
	return "sftp"
}

// destroy deletes the remote directory and the local binding.
func destroy(b *binding.Binding) error {
	h := remote.Host{Alias: b.SSH}
	if err := h.EnsureMaster(); err != nil {
		return err
	}
	// One rm -rf instead of an SFTP round trip per file.
	if _, err := h.Output("rm -rf -- " + remote.Quote(b.Dir)); err != nil {
		return fmt.Errorf("delete remote directory %s: %v", b.Dir, err)
	}
	if err := binding.Remove(b.Root); err != nil {
		return err
	}
	info("deleted %s:%s and the local binding", b.SSH, b.Dir)
	return nil
}

// status prints the binding and sync state.
func status(b *binding.Binding) error {
	fmt.Printf("sync root:  %s\n", b.Root)
	fmt.Printf("remote:     %s:%s\n", b.SSH, b.Dir)
	fmt.Printf("transfer:   %s\n", transport(b.Rsync))
	fmt.Printf("unpushed:   %s\n", unpushed(b))

	h := remote.Host{Alias: b.SSH}
	if err := h.EnsureMaster(); err != nil {
		fmt.Printf("reachable:  no (%v)\n", err)
		return nil
	}
	fmt.Printf("reachable:  yes\n")
	s, err := h.SFTP()
	if err != nil {
		return err
	}
	m, err := readManifest(b, s)
	s.Close()
	if err != nil {
		return err
	}
	if m.PushedAt == 0 {
		fmt.Printf("last push:  never\n")
	} else {
		fmt.Printf("last push:  %s\n", time.Unix(m.PushedAt, 0).Format("2006-01-02 15:04:05"))
	}

	out, err := h.Output(`d=` + remote.Quote(runDir(b)) + `; [ -d "$d" ] || exit 0
for f in "$d"/*; do
  [ -f "$f" ] || continue
  pid=$(sed -n 1p "$f"); t=$(sed -n 2p "$f"); c=$(sed -n 3p "$f")
  if kill -0 "$pid" 2>/dev/null; then s=running; else s=gone; fi
  printf '%s\t%s\t%s\t%s\n' "$pid" "$t" "$s" "$c"
done`)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 1 && lines[0] == "" {
		fmt.Printf("commands:   none\n")
		return nil
	}
	fmt.Printf("commands:   (record files in %s)\n", runDir(b))
	for _, l := range lines {
		parts := strings.SplitN(l, "\t", 4)
		if len(parts) != 4 {
			continue
		}
		started := parts[1]
		if sec, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
			started = time.Unix(sec, 0).Format("2006-01-02 15:04:05")
		}
		fmt.Printf("  pid %-7s %-7s started %s  %s\n", parts[0], parts[2], started, parts[3])
	}
	return nil
}

// unpushed counts local changes against the local manifest cache.
func unpushed(b *binding.Binding) string {
	data, err := os.ReadFile(binding.ManifestCache(b.Root))
	if err != nil {
		return "unknown (not pushed from here yet)"
	}
	m, err := manifest.Parse(data)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	local, err := fileset.Local(b.Root)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	changed, deleted := manifest.Diff(local, m)
	if len(changed) == 0 && len(deleted) == 0 {
		return "nothing"
	}
	return fmt.Sprintf("%d changed or new, %d deleted", len(changed), len(deleted))
}

// installSkill writes the skill built into this binary to dir/pigeon/SKILL.md,
// replacing any earlier copy.
func installSkill(dir string) error {
	target := filepath.Join(dir, "pigeon")
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(target, ".SKILL.md.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(pigeon.Skill); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	file := filepath.Join(target, "SKILL.md")
	if err := os.Rename(tmp.Name(), file); err != nil {
		return err
	}
	fmt.Printf("[pigeon] installed skill to %s\n", file)
	return nil
}
