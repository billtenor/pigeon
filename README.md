# pigeon

Run commands on a faster machine, as a prefix.

```
pigeon --bind fastbox:~/pigeon/myproject   # once per directory
pigeon --push npm test                     # sync local files, then run remotely
pigeon npm run build                       # run remotely, output streams back
pigeon --pull coverage/                    # bring results home
```

Your code stays on the local machine, where you (or your coding agent) edit it.
`pigeon` copies it to a bound directory on a remote machine over ssh, runs the
command there, and streams stdout, stderr and the exit code back. A command
without the prefix runs locally as usual.

pigeon is built for coding agents that live on a slow machine and
spend most of their wall-clock time waiting on builds and tests.

## Status

Early, usable. Remote targets: Linux, macOS and BSD with an ssh server. The
local side runs on Linux and macOS. The design (in Chinese) is in
[docs/design.zh.md](docs/design.zh.md).

## Install

```
go install github.com/billtenor/pigeon/cmd/pigeon@latest
```

or download a binary from the releases page. The local machine needs `ssh`
and `git`, and uses `rsync` when both sides have it. Hosts are aliases from
`~/.ssh/config`; key-based login must work without prompts.

On the target, raise sshd's `MaxSessions` (default 10) if several agents will
run pigeon at once, since they share one connection.

## Design in short

- **Stateless prefix.** Every remote command says so itself; there is no
  "enter remote mode". Forgetting the prefix just runs the command locally.
- **Explicit, one-way sync.** `--push` and `--pull` move files; nothing syncs
  behind your back. A push overwrites the remote, a pull overwrites local
  files; there are no conflict checks or locks. `.gitignore` decides which
  files are synced.
- **Per-directory binding.** `pigeon --bind host:dir` writes `.pigeon/` into the
  current directory. Subdirectories find it by walking up, like git finds `.git`.
- **Only an ssh server on the target.** Nothing is installed remotely: commands
  run through ssh, files move over the server's built-in SFTP, or over rsync
  when the target has it. Hosts are `~/.ssh/config` aliases; connections are
  reused with ControlMaster.
- **No runtime management.** The target machine's login shell provides the
  toolchain (mise, nvm, system packages...). pigeon knows no languages.
- **Simple rules.** pigeon adds no checks on top of ssh, rsync and your
  command. Exit code 125 means pigeon itself failed (usage, binding, sync,
  size limit); anything else, including ssh's own 255, is passed through.

## Agent skill

[skills/pigeon/SKILL.md](skills/pigeon/SKILL.md) teaches a coding agent when
and how to use pigeon. The binary carries the skill of its own version; write
it into your agent's skill directory:

```
pigeon --install-skill ~/.claude/skills
```

This creates `~/.claude/skills/pigeon/SKILL.md`. Run it again after upgrading
pigeon to keep the skill in step with the binary.

## License

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)
(SPDX: `LicenseRef-MITNC-1.0`): MIT terms for everyone except Anthropic,
PBC and its affiliates, crawlers, pipelines and products. This is a
source-available license, not an OSI-approved open source license. See
[the-shop/mitnc](https://github.com/the-shop/mitnc) for details.
