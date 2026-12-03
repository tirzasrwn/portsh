# portsh ui — self-contained curl store editor

Date: 2026-12-03
Status: draft for approval

## Intent

`portsh ui` currently `syscall.Exec`s `portlog ui`, so portsh cannot be installed
or run on its own and its editor UX depends on another binary being in `PATH`.
Portsh should ship its own browser UI for the `./curls/<service>.curl` store
that it already reads through `--service` / `<stored-service>`.

## Goals

- `portsh ui` works with nothing but the portsh binary and a browser.
- Same store, same file format (`curls/<name>.curl`, one copied Portainer cURL each).
- Same editing loop people already know from `portlog ui`: list, edit, create,
  rename, delete, update the container id, fix `.gitignore`.
- Read-only posture unchanged: the UI only edits local files, never the container.

## Non-goals

- No log viewer, no log follow, no exec from the browser.
- No sharing store code with portlog at runtime (separate repos, separate modules).
- No auth beyond loopback + per-run token; no remote access.
- No new third-party dependencies.

## Constraints

- Go stdlib only (`net/http`, `html/template`, `embed`), matching portlog.
- Loopback bind only; `--addr` rejects non-loopback hosts, as portlog does.
- Service names: `^[a-z0-9][a-z0-9._-]{0,63}$`.
- A stored curl must pass portsh's `parseCurl` (exec POST or logs GET endpoint).
- Container id rewrite accepts a full 64-char lowercase hex id only.

## Approaches

1. **Port the web UI into portsh** (chosen). Copy the list/save/delete/gitignore
   handlers, the embedded template, and the store helpers; adapt them to
   portsh's `curlRequest` (`url *url.URL` instead of `Request{BaseURL, Path}`).
   Cost: ~600 lines duplicated across two repos. Benefit: identical UX, zero
   coupling, no risk to portlog.
2. **Terminal editor** (`$EDITOR` + numbered list). ~150 lines, no HTML, but
   loses the table and the browser workflow the human already uses.
3. **Shared package used by both binaries.** Requires a module or `replace`
   between repos; that recreates the coupling the request is removing.

## Design

New files in `/home/developer/personal/portsh`:

- `ui.go` — `uiServer` (dir + token + template), handlers `handleList`,
  `handleSave`, `handleDelete`, `handleGitignore`, token middleware,
  `normalizeUIAddr`, `runUI(args)` for the `ui` subcommand.
- `ui.html` — embedded template, ported from portlog with the title and the
  gitignore warning text saying `portsh`.
- `store.go` — `listServices`, `readService` (reuse `resolveService` where it
  fits), `writeService` (0600, temp + rename), `deleteService`,
  `gitStoreStatus`, `appendGitignore`. `serviceNameRE` and
  `defaultStoreDir` already exist in `main.go`.
- `ui_test.go` — handler tests against `t.TempDir()` stores, plus
  `rewriteContainer` unit tests.

Changes to `main.go`:

- `portsh ui [flags]` routes to `runUI(os.Args[2:])`.
- Delete `execPortlogUI`.
- Usage text: `portsh ui [-addr host:port] [-no-open]`.

Flags: `-addr` (default `127.0.0.1:0`), `-no-open`. No store-dir flag: the store
is always `./curls`, same as `--service`.

### Data shown per row

Name, host, container segment (or "logs" / "exec"), path, relative age, corrupt
flag (parse failure), and the raw curl text in the editor.

### Endpoints

- `GET /` — table + editor form. Token in `?t=`, sets an HttpOnly,
  SameSite=Strict cookie named `portsh_ui`.
- `POST /save` — validate name, validate curl via `parseCurl`, apply an optional
  container-id change, write 0600. An existing name that is not the one being
  edited is refused (`409`) with no writes: creating over a stored service is a
  two-step (delete, then save).
- `POST /delete` — validate name, remove file.
- `POST /gitignore` — append `curls/` to the repo's top-level `.gitignore` when
  the store is inside a git repo and not ignored; the page shows a warning until
  then.

Mutating requests must be same-origin and carry the token cookie.

- `?t=<token>` is accepted on any method and sets the cookie; a request with
  neither the query token nor the cookie is `401`. Non-GET requests must also be
  same-origin.

### Container-id field

Shown only when the stored curl has a `/containers/<id>/` segment. A new value
must be 64 lowercase hex. The rewrite is skipped when the *container segment* in
the textarea differs from the segment in the stored file for that same name
(the human pasted a fresh curl); everything outside the segment may be edited
in the same save. With no stored file (new service) the field is applied if it
is a valid 64-hex id.

## Tests

- `TestListServices`, `TestWriteService`, `TestValidServiceName` (store file
  rules, 0600, temp+rename, invalid names rejected).
- `TestHandleList` (renders stored names, flags corrupt curl, warns on
  non-ignored git store).
- `TestHandleSave` (rejects bad name, bad curl, existing other name; writes good
  curl; rewrites container id; stale container field ignored after paste;
  edit-plus-id applies).
- `TestHandleAuth` (no token `401`, query token sets cookie, POST cross-origin
  `403`).
- `TestHandleDelete`, `TestHandleGitignore` (adds line once).
- `TestNormalizeUIAddr` (bare port, localhost, loopback ok; public IP,
  hostname, bad port rejected).
- `TestRewriteContainer` (exec path and logs path, missing segment errors).
- `TestRunUIRoutes` — `runUI` rejects unknown flags; no network needed.

## Security notes

- Store files hold live Portainer cookies: 0600, never logged, never embedded
  in the HTML response body (only in the textarea of that service's form).
- Token is random per run; serve on loopback only.
- The UI never contacts Portainer, so it cannot mutate a container.

## Decisions made while writing this up

- No implicit rename. The name field is what gets written; saving under a new
  name creates a second service, and removing the old one is its own delete
  click. No silent overwrite, no delete-on-save.
- Container-id stale check compares the container segment only (portlog's rule),
  against the stored file with the same name.
- The per-run token is accepted as `?t=` on any method (it is a loopback secret
  printed at startup) and sets the cookie; non-GET also requires same-origin.
