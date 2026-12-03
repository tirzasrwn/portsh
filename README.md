# portsh

`portsh` opens an interactive shell in a Docker container through Portainer's exec API and WebSocket endpoint. It consumes an exec cURL command copied from the Portainer web interface, allowing short-lived authentication values to be supplied without storing them in configuration.

## Requirements

- Go 1.25 or newer
- A Portainer account with permission to execute commands in the target container
- Linux or another system providing `/dev/tty`

## Build

```sh
go build -o portsh .
```

## Usage

You must copy the **exec endpoint request**, not the WebSocket request or the container page URL:

1. Open Portainer in your browser and navigate to the container console.
2. Open the browser developer tools and select the **Network** tab.
3. Start the console connection in Portainer.
4. Find the `POST` request whose URL ends with `/docker/containers/<container-id>/exec` or `/docker/v<api-version>/containers/<container-id>/exec`.
5. Right-click that request and choose **Copy** -> **Copy as cURL**.
6. Pipe the copied cURL command into `portsh`:

```sh
xclip -selection clipboard -out | ./portsh
```

Do not copy the subsequent `/api/websocket/exec` request. `portsh` creates the exec session from the copied POST request and constructs the WebSocket connection itself.

Alternatively, save the copied exec endpoint cURL command to a file:

```sh
./portsh --curl-file request.curl
```

## Stored services and the shared editor

`portsh` reads the same `./curls/<service>.curl` store as `portlog`:

```sh
portsh api                         # runs curls/api.curl
portsh --service api               # same, explicit
portsh ui                          # local browser editor for the same store
```

One curl per container is enough. A stored logs curl (`GET .../logs?tail=...`)
becomes the exec request automatically: the path is switched to `/exec`, the
logs query string is dropped, and a default interactive body is supplied
(`--cmd` then rewrites it). A stored exec curl is used as-is. An `-exec` suffix
is optional, not required. `curls/` holds live credentials and is
gitignored: the repo also ignores `*.curl` and `/curl.txt`, so a copied request
outside `curls/` cannot be committed by accident.

`portsh ui` serves its own editor for the store — no other binary needed:

```sh
portsh ui                       # prints http://127.0.0.1:<port>/?t=<token>, opens a browser
portsh ui -no-open              # print the URL only
portsh ui -addr 127.0.0.1:8080  # fixed loopback port
```

It binds loopback only (a non-loopback `-addr` is refused), every request needs
the per-run token, and the page lists, edits, adds, and deletes
`curls/<service>.curl`. Saving under a name that already belongs to another
service is refused. The page never contacts Portainer.

To run a single command instead of opening an interactive shell:

```sh
./portsh --curl-file request.curl --cmd "ls -la /app"
```

`--cmd` wraps the value in `/bin/sh -c`, prints the output, and exits with the command's exit status, so it works in scripts and CI. The output has stderr merged into stdout: Portainer's exec WebSocket drops the separate stderr stream.

## Read-only by default

`portsh` only runs observation commands unless you pass `-allow-write`. The
default-deny allowlist is `ls cat head tail grep egrep zgrep zcat sed awk jq wc
sort uniq cut tr nl od xxd strings file stat du df find realpath readlink
basename dirname diff cmp id whoami hostname uname date uptime free ps lsblk
lsof ss netstat ip route journalctl dmesg printenv nproc getent tree which
md5sum sha1sum sha256sum systemctl service docker kubectl`, with per-argument
limits: no `find -delete/-exec`, no `sed -i` or `w`, no `sort/uniq -o`, no
`date -s`, no bare `hostname <name>`, no `journalctl --vacuum/--rotate/--flush`,
no `ip set/add/del/change/flush/replace`, `systemctl`/`service` only
status/show/cat/list-/is-, and `docker`/`kubectl` only read verbs.

Chaining (`; && || &`), a `||` or a pipe glued to the next command (`ls |rm`),
redirection (`< >`), command substitution (backtick, `$( )`, `${ }`),
`system(`/`|getline` and a bare interactive shell are refused; pipes are fine
when every segment is allowlisted, and `2>/dev/null` / `2>&1` are stripped
before the check. `sed` rejects in-place editing in any short-flag cluster
(`-i`, `-ni`) and a script file (`-f`, `-nf`), `sort` rejects `-oFILE` and any
cluster hiding `o`, `hostname` rejects `-Ffile` and any cluster hiding `F`,
`awk` rejects script files (`-f`/`--file`), output pipes and `@load`/`@include`,
and `xxd` rejects `-r` and an output-file argument. GNU long options are refused
by any unambiguous abbreviation too (`--in-p`, `--out=`, `--fil=`).

```sh
./portsh --curl-file request.curl --cmd "rm -rf /app"   # exit 3, blocked
./portsh --curl-file request.curl -allow-write --cmd "sed -i 's/a/b/' /app/c.yaml"
```

The gate is best effort, not a sandbox: it is a default-deny allowlist plus a shell-metacharacter ban, not a full shell parser.

A cURL command may also be passed as an argument. Run `./portsh -h` to see all options.

The CLI extracts the Portainer URL, cookies, CSRF token, request body, endpoint ID, and TLS setting. It creates the Docker exec instance and attaches the local terminal to its WebSocket connection.

Do not commit copied cURL requests: they can contain active credentials. Use `--insecure` only with Portainer installations whose TLS certificate you trust through another mechanism. A stored curl that carries `-k` still disables verification, but `portsh` prints a warning when you did not pass `--insecure` yourself.

## Test

```sh
go test ./...
go vet ./...
```

## License

GNU General Public License, version 2. See [LICENSE](LICENSE).
