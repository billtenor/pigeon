package cli

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		args []string
		want Options
	}{
		{[]string{"npm", "test"}, Options{Command: []string{"npm", "test"}}},
		{[]string{"npm", "test", "--push"}, Options{Command: []string{"npm", "test", "--push"}}},
		{[]string{"--push", "npm", "test"}, Options{Push: true, Command: []string{"npm", "test"}}},
		{[]string{"--push"}, Options{Push: true}},
		{[]string{"--push", "--max-size", "200M"}, Options{Push: true, MaxSize: 200 << 20}},
		{[]string{"--push", "--max-size=1G", "make"}, Options{Push: true, MaxSize: 1 << 30, Command: []string{"make"}}},
		{[]string{"--pull"}, Options{Pull: true}},
		{[]string{"--pull", "coverage/", "report.xml"}, Options{Pull: true, PullPaths: []string{"coverage/", "report.xml"}}},
		{[]string{"--pull", "a", "--max-size", "10K", "b"}, Options{Pull: true, PullPaths: []string{"a", "b"}, MaxSize: 10 << 10}},
		{[]string{"--bind", "box:~/x"}, Options{Bind: "box:~/x"}},
		{[]string{"--bind=box:/srv/x"}, Options{Bind: "box:/srv/x"}},
		{[]string{"--unbind"}, Options{Unbind: true}},
		{[]string{"--status"}, Options{Status: true}},
		{[]string{"--destroy"}, Options{Destroy: true}},
		{[]string{"--help"}, Options{Help: true}},
		{[]string{"--install-skill", "~/.claude/skills"}, Options{SkillDir: "~/.claude/skills"}},
		{[]string{"--install-skill=/x"}, Options{SkillDir: "/x"}},
		{[]string{"--", "-weird", "--push"}, Options{Command: []string{"-weird", "--push"}}},
		{[]string{"--push", "--", "ls"}, Options{Push: true, Command: []string{"ls"}}},
		{[]string{"-"}, Options{Command: []string{"-"}}},
	}
	for _, c := range cases {
		got, err := Parse(c.args)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.args, err)
			continue
		}
		if c.want.MaxSize == 0 {
			c.want.MaxSize = DefaultMaxSize
		}
		if !reflect.DeepEqual(*got, c.want) {
			t.Errorf("Parse(%q) = %+v, want %+v", c.args, *got, c.want)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
	}{
		{nil, "nothing to do"},
		{[]string{"--frobnicate"}, "unknown option"},
		{[]string{"--status", "--pull"}, "cannot be used together"},
		{[]string{"--push", "--pull"}, "cannot be combined"},
		{[]string{"--push", "--status"}, "cannot be combined"},
		{[]string{"--status", "ls"}, "cannot be followed by a command"},
		{[]string{"--pull", "--", "ls"}, "--pull cannot be followed by a command"},
		{[]string{"--bind"}, "needs a value"},
		{[]string{"--bind="}, "needs <host>:<dir>"},
		{[]string{"--push=1"}, "takes no value"},
		{[]string{"--max-size", "10M", "ls"}, "only applies to"},
		{[]string{"--push", "--max-size", "lots"}, "invalid size"},
		{[]string{"--"}, "must be followed by a command"},
		{[]string{"--install-skill"}, "needs a value"},
		{[]string{"--install-skill="}, "needs a directory"},
		{[]string{"--install-skill", "d", "--status"}, "cannot be used together"},
		{[]string{"--push", "--install-skill", "d"}, "cannot be combined"},
	}
	for _, c := range cases {
		_, err := Parse(c.args)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("Parse(%q) error = %v, want containing %q", c.args, err, c.msg)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"0": 0, "123": 123, "10K": 10 << 10, "50m": 50 << 20, "2G": 2 << 30, "3MB": 3 << 20} {
		got, err := ParseSize(in)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "M", "1T", "-1", "1.5M", "99999999999999999999G"} {
		if _, err := ParseSize(in); err == nil {
			t.Errorf("ParseSize(%q) succeeded, want error", in)
		}
	}
}
