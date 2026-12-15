---
name: pigeon
description: Run CPU-heavy commands (build, compile, test, lint, typecheck) on a faster remote machine by prefixing them with `pigeon`. Use when the working directory or one of its parents is bound with pigeon (a `.pigeon/` directory exists) and a command is slow because it is CPU-bound. Not for commands that depend on local state.
---

# pigeon

`pigeon <command>` runs `<command>` on a remote machine bound to the current
directory, and streams its stdout, stderr and exit code back. Without the
prefix, a command runs locally as usual.

## Check first

Run `pigeon --status`. It shows the bound host and remote directory, whether
the host is reachable, and how many local files changed since the last push.
If it reports no binding, do not bind one yourself: ask the user.

## Workflow

1. Edit files locally, as usual. The remote copy does not change by itself.
2. Push and run in one step: `pigeon --push npm test`.
   After the first push, `pigeon <command>` alone runs against the last pushed
   version. pigeon does not check or warn about unpushed changes: a stale or
   missing file just makes the remote command fail on its own. Push after
   editing; `pigeon --status` shows what is unpushed.
3. Bring back files the command produced, when you need them:
   `pigeon --pull coverage/ report.xml`. Files are pulled into the same paths
   locally.

Sync is a plain overwrite in one direction: a push makes the remote match your
local files, a pull overwrites local files with the remote ones that changed.
There is no conflict check. Treat the remote copy as run-only and never edit
source files there.

## What to run remotely

Good: build, compile, test, lint, typecheck, and installing dependencies for
those (`pigeon npm ci`, `pigeon uv sync`). Dependency directories ignored by
`.gitignore` live only on the remote side and are never overwritten by a push.

Keep local: anything that depends on this machine's state — local daemons and
services, logins and credentials, process management, git operations, opening
files in an editor.

## Rules

- Commands run with argv as given, not through a shell. For shell syntax,
  write `pigeon sh -c 'npm run build && npm test'`.
- In `pigeon npm test | tail -50`, only `npm test` runs remotely; `tail` runs
  locally.
- pigeon options go before the command: `pigeon --push npm test`, not
  `pigeon npm test --push`.
- Paths under the local project in arguments and output are translated
  automatically, so error locations can be opened locally.
- Exit code 125 together with stderr lines starting with `[pigeon]` means
  pigeon itself failed (usage error, no binding, push/pull failed, size
  limit). Exit code 255 with an ssh error message means the connection
  failed. Neither says anything about the code. If the host is unreachable,
  run the command locally instead.
- Do not use `--bind` or `--destroy` on your own. Choosing a machine and
  deleting a remote directory are the user's decisions.
