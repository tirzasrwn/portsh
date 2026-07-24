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
5. Right-click that request and choose **Copy** → **Copy as cURL**.
6. Pipe the copied cURL command into `portsh`:

```sh
xclip -selection clipboard -out | ./portsh
```

Do not copy the subsequent `/api/websocket/exec` request. `portsh` creates the exec session from the copied POST request and constructs the WebSocket connection itself.

Alternatively, save the copied exec endpoint cURL command to a file:

```sh
./portsh --curl-file request.curl
```

A cURL command may also be passed as an argument. Run `./portsh -h` to see all options.

The CLI extracts the Portainer URL, cookies, CSRF token, request body, endpoint ID, and TLS setting. It creates the Docker exec instance and attaches the local terminal to its WebSocket connection.

Do not commit copied cURL requests: they can contain active credentials. Use `--insecure` only with Portainer installations whose TLS certificate you trust through another mechanism.

## Test

```sh
go test ./...
go vet ./...
```

## License

GNU General Public License, version 2. See [LICENSE](LICENSE).
