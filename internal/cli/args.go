// Package cli parses pigeon's command line.
package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// DefaultMaxSize is the default cap on bytes transferred by one push or pull.
const DefaultMaxSize int64 = 50 << 20

// Options is the parsed command line.
type Options struct {
	Push      bool
	Pull      bool
	PullPaths []string
	Bind      string
	Unbind    bool
	Status    bool
	Destroy   bool
	Help      bool
	SkillDir  string // --install-skill <dir>
	MaxSize   int64  // bytes; DefaultMaxSize unless --max-size was given
	Command   []string
}

// Usage is printed by --help.
const Usage = `Usage:
  pigeon <command> [args...]            run a command in the bound remote directory
  pigeon --push [<command> [args...]]   push local files, then optionally run a command
  pigeon --pull [<path>...]             pull remote changes, or the given paths
  pigeon --bind <host>:<dir>            bind the current directory to a remote directory
  pigeon --unbind                       remove the local binding, keep the remote directory
  pigeon --status                       show binding and sync status
  pigeon --destroy                      delete the remote directory and the local binding
  pigeon --install-skill <dir>          write the agent skill to <dir>/pigeon/SKILL.md
  pigeon --help                         show this help

Options:
  --max-size <size>   raise the transfer cap for this push or pull (default 50M; units K, M, G)
  --                  end of pigeon options, for commands that start with '-'

pigeon options go before the command. Everything from the first argument that
does not start with '-' is the command, passed to the remote side as argv.
Exit code 125 means pigeon itself failed; any other code is the command's own.
`

var errNoCommand = errors.New("nothing to do: give a command, or one of --push, --pull, --bind, --unbind, --status, --destroy, --install-skill, --help")

// Parse parses pigeon's arguments (without the program name).
func Parse(args []string) (*Options, error) {
	o := &Options{MaxSize: DefaultMaxSize}
	maxSizeSet := false
	sawDashDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.Command = args[i+1:]
			sawDashDash = true
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name, val, hasVal := strings.Cut(a, "=")
			takeValue := func() (string, error) {
				if hasVal {
					return val, nil
				}
				if i+1 >= len(args) {
					return "", fmt.Errorf("%s needs a value", name)
				}
				i++
				return args[i], nil
			}
			flag := func(p *bool) error {
				if hasVal {
					return fmt.Errorf("%s takes no value", name)
				}
				*p = true
				return nil
			}
			var err error
			switch name {
			case "--push":
				err = flag(&o.Push)
			case "--pull":
				err = flag(&o.Pull)
			case "--unbind":
				err = flag(&o.Unbind)
			case "--status":
				err = flag(&o.Status)
			case "--destroy":
				err = flag(&o.Destroy)
			case "--help":
				err = flag(&o.Help)
			case "--bind":
				o.Bind, err = takeValue()
				if err == nil && o.Bind == "" {
					err = errors.New("--bind needs <host>:<dir>")
				}
			case "--install-skill":
				o.SkillDir, err = takeValue()
				if err == nil && o.SkillDir == "" {
					err = errors.New("--install-skill needs a directory")
				}
			case "--max-size":
				var v string
				if v, err = takeValue(); err == nil {
					o.MaxSize, err = ParseSize(v)
					maxSizeSet = true
				}
			default:
				err = fmt.Errorf("unknown option %s (pigeon options go before the command; use -- if the command itself starts with '-')", a)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		if o.Pull {
			o.PullPaths = append(o.PullPaths, a)
			continue
		}
		o.Command = args[i:]
		break
	}

	exclusive := []string{}
	for _, e := range []struct {
		on   bool
		name string
	}{{o.Bind != "", "--bind"}, {o.Unbind, "--unbind"}, {o.Pull, "--pull"}, {o.Status, "--status"}, {o.Destroy, "--destroy"}, {o.SkillDir != "", "--install-skill"}, {o.Help, "--help"}} {
		if e.on {
			exclusive = append(exclusive, e.name)
		}
	}
	if len(exclusive) > 1 {
		return nil, fmt.Errorf("%s cannot be used together; use one at a time", strings.Join(exclusive, " and "))
	}
	if len(exclusive) == 1 {
		if o.Push {
			return nil, fmt.Errorf("--push cannot be combined with %s", exclusive[0])
		}
		if len(o.Command) > 0 || sawDashDash {
			if o.Pull {
				return nil, errors.New("--pull cannot be followed by a command; run the command separately")
			}
			return nil, fmt.Errorf("%s cannot be followed by a command", exclusive[0])
		}
	}
	if sawDashDash && len(o.Command) == 0 {
		return nil, errors.New("-- must be followed by a command")
	}
	if maxSizeSet && !o.Push && !o.Pull {
		return nil, errors.New("--max-size only applies to --push or --pull")
	}
	if len(exclusive) == 0 && !o.Push && len(o.Command) == 0 {
		return nil, errNoCommand
	}
	return o, nil
}

var sizeRE = regexp.MustCompile(`^(\d+)([KkMmGg]?)[Bb]?$`)

// ParseSize parses sizes like 200M, 1G, 512K or a plain byte count.
func ParseSize(s string) (int64, error) {
	m := sizeRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("invalid size %q (examples: 200M, 1G, 512K)", s)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	shift := map[string]uint{"": 0, "k": 10, "m": 20, "g": 30}[strings.ToLower(m[2])]
	if n > (1<<62)>>shift {
		return 0, fmt.Errorf("size %q is too large", s)
	}
	return n << shift, nil
}

// FormatSize renders a byte count for humans, e.g. 43.2M.
func FormatSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}
