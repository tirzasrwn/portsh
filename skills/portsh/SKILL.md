---
name: portsh
description: Use when running a command or opening a shell inside a container behind Portainer from the CLI — "exec into the container", "check the file inside the container", "docker exec equivalent through Portainer", when a copied Portainer exec cURL exists, or when portsh fails with 403 CSRF token invalid, "URL is not a Portainer container endpoint (logs or exec)", "input must begin with curl", or "open controlling terminal".
---

# portsh — container exec through Portainer

`portsh` parses a curl copied from the Portainer browser DevTools, POSTs the
Docker exec endpoint, then attaches the terminal to Portainer's exec WebSocket.
One exec session per call.

Binary: `~/.local/bin/portsh`. Resolve it with `which portsh` first; do not hunt
the filesystem with `find`, `locate`, or directory crawling. Source and build:
`go build -o portsh .` in the portsh repo (`/home/developer/personal/portsh`), then
copy to `~/.local/bin`.

## Stored services and the shared editor

`portsh` reads the same `./curls/<service>.curl` store as `portlog`:

```bash
portsh api                   # reads ./curls/api.curl
portsh --service api         # same, explicit
portsh ui                    # local browser editor for the same store
```

One curl per container is enough: a stored logs curl (`GET .../logs?tail=...`)
is converted to the exec request (path `/exec`, logs query dropped, default
interactive body; `--cmd` then rewrites the body). A stored exec curl is used
as-is, and `portlog` reads logs from an exec curl too. The `-exec` suffix is
optional. `portsh ui` serves its own loopback-only editor for that store (token
URL printed at startup); `portlog ui` still works on the same files. Do not
start either unasked and do not screenshot or paste the page. The human adds and
refreshes curls there — never write or print `curls/*.curl` yourself, and never
swap a container id (only the human may).

`portlog` is the companion for reading logs from the same store; use it when a
debug needs both logs and an exec into the same container.

## Read-only only (hard rule)

`portsh` is for observing the container. It never changes it — not the config,
not the files, not the services, not the logs, not the clock, not permissions.

When a fix is needed, print the exact command for the human and stop. They run
it themselves. This is a security boundary, not a courtesy, and it does not
relax because the fix is small, urgent, obviously correct, or already
"confirmed" earlier in the conversation.

Allowed binaries (default-deny allowlist): `ls cat head tail grep egrep zgrep
zcat sed awk jq wc sort uniq cut tr nl od xxd strings file stat du df find
realpath readlink basename dirname diff cmp id whoami hostname uname date uptime
free ps lsblk lsof ss netstat ip route journalctl dmesg printenv nproc getent
tree which md5sum sha1sum sha256sum systemctl service docker kubectl`.

Per-argument limits on those binaries:

- `find`: no `-delete -exec -execdir -ok -okdir -fprint -fprint0 -fls -fprintf`
- `sed`: no in-place edit in any short cluster (`-i`, `-ni`, `-i.bak`) or `--in-place`; no script file (`-f`, `-nf`, `--file`); no `w` / `W` / `e` command
- `sort`, `uniq`: no `-o` (including `-oFILE` or an `o` hidden in a cluster) or `--output`; no `--compress-program`
- `date`: no `-s` / `--set`
- `hostname`: no `-F`/`--file` (including a cluster hiding `F`); a bare name renames the host
- `journalctl`: no `--vacuum*`, `--rotate`, `--flush`
- `ip`: no `set add del change flush replace`
- `systemctl`, `service`: only `status show cat list-* is-* --version --help`
- `docker`, `kubectl`: only `inspect logs ps stats images version info get describe top`
- `awk`: no script file (`-f`, `-nf`, `--file`), no output pipe (`|`), no `@load`/`@include`, no `system(`/`|getline` (whitespace and shell quote splicing are handled)
- `xxd`: no `-r`/`--revert`; only one file argument (an output file is refused)

GNU long options are refused by any unambiguous abbreviation (`--in-p`, `--out=`, `--fil=`), not only the full spelling.

Everything else is refused, including any binary not on the list. Pipes are
allowed when every segment's binary is allowlisted; a `||` or a pipe glued to
the next word (`ls |rm`) is refused, while a quoted alternation such as
`grep 'a|b' file` still works. These characters are
refused: `; & > <` backtick, newline, tab; also `$(` and `${`. `2>/dev/null`
and `2>&1` are stripped first, then allowed. `system(` and `|getline` are
refused as interpreter escapes. This is a best-effort allowlist, not a
sandbox: hand over anything that looks like a write instead of probing the
edge.

Mechanism: `portsh` itself is read-only by default. A write command exits 3 with
`read-only mode: "<bin>" is not on the read-only allowlist` and the command to
hand over. A block is the answer, not an obstacle: relay the command, do not
rephrase it to slip past the gate, and never pass `-allow-write` (that flag
belongs to the human).
One command per call — no `;`, no `&&`, even when both parts only read.

| Rationalization | Reality |
|---|---|
| "User asked for the fix, that is permission" | The human runs write commands. Say the command and stop. |
| "It is just a config value / one line" | Any write to prod is theirs to make, not yours. |
| "I will back it up first, so it is safe" | Backups need `cp`; still a write. Hand it over. |
| "They already said 'gas' / 'go ahead'" | Ask them to run it. Do not self-authorize. |
| "The guard blocks the whole compound command, I will split it" | Splitting a write into segments is the same write. |
| "Read via a side effect" (write temp file, restart to reload) | Still mutation. Stop. |

Red flags: "before I change this", "let me apply", "I'll restart quickly",
writing with `printf`/`awk`/`sed`/`dd`, `2>/dev/null`, chained `&& grep` after
a write, or editing the guard to get past it.

## Get the cURL right

Portainer → container → Console → DevTools → Network → start the console, then
copy as cURL the **POST request ending in `/containers/<id>/exec`** (with or
without `/docker/v1.41/` in the path).

The copy **must** carry both the `portainer_api_key` cookie (`-b ...`) and the
`X-CSRF-Token` header. A copy with only the CSRF header always fails with
`403 Forbidden - CSRF token invalid`.

Do not copy `/api/websocket/exec`; portsh builds that connection itself.
Add `-k` in the copied command, or pass `--insecure`, for self-signed certs. A
stored curl that carries `-k` still disables verification, but portsh prints a
warning when you did not pass `--insecure` yourself. Chrome-style
`--data-raw $'...'` bodies are decoded (ANSI-C escapes, hex bytes, line
continuations). Body-changing flags portsh cannot reproduce
(`--data-urlencode`, `--json`, `-F/--form`, `-T/--upload-file`) are refused with
an error instead of silently dropped.

## Run

```bash
portsh --curl-file curl.txt                              # interactive shell
portsh --curl-file curl.txt --cmd "ls -la /app"          # one command, then exit
portsh '<curl ...>' --cmd "tail -n 50 /var/log/app.log"  # inline curl
xclip -o -selection clipboard | portsh --cmd "df -h"     # from clipboard
```

Agents always use `--cmd`; the read-only default refuses a bare interactive
shell, and `-allow-write` is for the human. `--cmd` wraps the
value in `/bin/sh -c`, prints output, and exits with the command's exit status —
make it do the work in one call, e.g. `--cmd "sed -n '1,40p' /app/config.yaml"`.

`--cmd` forces `Tty=true` so stderr is merged into stdout; there is no separate
stderr stream. `--timeout` (default `30s`) covers both the HTTP POST and the
WebSocket handshake. A long-running command is limited by the host's docker
exec, not by that timeout, but the closing inspect call still needs to answer.

Normal shell exit arrives as an abrupt WebSocket close (1006) or EOF; portsh
treats that as success. Do not chase 1006 as an error. A dropped connection
mid-command is now an error, not a fake exit code. There is deliberately no
read deadline: a silent command keeps running, and a dead server waits until
you interrupt it (Ctrl-C).

Exit codes: `0` success, the remote command's status when it ran, `3` when the
read-only gate refuses the command, `1` for any other portsh error.

## Failure modes

| Symptom | Cause |
|---|---|
| `403 Forbidden - CSRF token invalid` | cookie or `X-CSRF-Token` missing from the copy, or the pair went stale — re-copy while logged in |
| `HTTP 401` / `HTTP 403` without CSRF wording | session expired; re-copy the cURL |
| `input must begin with curl` | pasted body only, or a shell wrapper around the command |
| `URL is not a Portainer container endpoint (logs or exec)` | copied the `/api/websocket/exec` request, the console page URL, or an unrelated endpoint |
| `cURL request body must be valid JSON` | `--data` missing or the copy was truncated |
| `could not find endpoint ID in exec URL` | URL is not under `/api/endpoints/<id>/docker/...` |
| `provide the copied ... cURL command` | no `--curl-file`, no argument, and stdin is a terminal |
| `open controlling terminal` | interactive mode in a non-TTY session — use `--cmd` |
| `create exec: context deadline exceeded` | Portainer unreachable or slow; raise `--timeout` |
| exit code is the command's, output empty | command wrote only to stderr on a non-TTY path, or the container exited before attach |

Exit codes: `0` success, the remote command's status when it ran, `1` for any
portsh error.

## Safety

- Never echo, log, commit, or paste the `portainer_api_key` cookie or
  `X-CSRF-Token`. Keep the stored curl in a gitignored file; the portsh repo
  ignores `curls/`, any `*.curl`, and `/curl.txt`, so a copied request outside
  the store still cannot be committed by accident.
- `portsh` runs in read-only mode unless the human passes `-allow-write`. Only
  allowlisted observation commands run (see "Read-only only"); anything else is
  handed to the human.
- The cURL is an active credential — treat it like a password and re-copy rather
  than sharing it.
