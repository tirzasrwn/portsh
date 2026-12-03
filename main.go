package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/term"
)

type options struct {
	curlFile   string
	insecure   bool
	timeout    time.Duration
	cmd        string
	allowWrite bool
	service    string
}

const defaultStoreDir = "curls"

var serviceNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// guardReadOnly is the default posture: observation only. Changing the
// container needs an explicit -allow-write from the human.
func (o options) guardReadOnly() error {
	if o.allowWrite {
		return nil
	}
	return readOnlyError(o.cmd)
}

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portsh:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func run() (int, error) {
	if len(os.Args) > 1 && os.Args[1] == "ui" {
		return 0, execPortlogUI(os.Args[2:])
	}

	var opts options
	flag.StringVar(&opts.curlFile, "curl-file", "", "read the copied Portainer exec endpoint cURL command from a file")
	flag.StringVar(&opts.cmd, "cmd", "", "run a command with /bin/sh -c instead of an interactive shell, and exit with its status")
	flag.BoolVar(&opts.insecure, "insecure", false, "skip TLS certificate verification")
	flag.DurationVar(&opts.timeout, "timeout", 30*time.Second, "HTTP and WebSocket connection timeout")
	flag.BoolVar(&opts.allowWrite, "allow-write", false, "allow commands that change the container (default is read-only)")
	flag.StringVar(&opts.service, "service", "", "read the stored curl from ./curls/<name>.curl")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: portsh [options] [copied exec cURL command]")
		fmt.Fprintln(flag.CommandLine.Output(), "       portsh [options] <stored-service>")
		fmt.Fprintln(flag.CommandLine.Output(), "       portsh ui [portlog ui arguments]")
		fmt.Fprintln(flag.CommandLine.Output(), "\nCopy as cURL the Portainer POST request ending in /containers/<id>/exec.")
		fmt.Fprintln(flag.CommandLine.Output(), "A stored service is read from ./curls/<name>.curl; `portsh ui` opens the same editor as portlog.")
		fmt.Fprintln(flag.CommandLine.Output(), "Do not copy the /api/websocket/exec request; portsh creates that connection.")
		fmt.Fprintln(flag.CommandLine.Output(), "\nOptions:")
		flag.PrintDefaults()
	}
	flag.Parse()

	if err := opts.guardReadOnly(); err != nil {
		return 3, err
	}

	raw, err := readStoreInput(opts, flag.Args())
	if err != nil {
		return 0, err
	}
	req, err := parseCurl(raw)
	if err != nil {
		return 0, err
	}
	req, err = deriveExec(req)
	if err != nil {
		return 0, err
	}
	if req.insecure {
		opts.insecure = true
	}
	if opts.cmd != "" {
		req.body, err = rewriteExecBody(req.body, opts.cmd)
		if err != nil {
			return 0, err
		}
	}

	execID, err := createExec(req, opts)
	if err != nil {
		return 0, err
	}
	if opts.cmd != "" {
		return runCommand(req, execID, opts)
	}
	return 0, attach(req, execID, opts)
}

// readStoreInput prefers --service, then a bare stored service name, then the
// copied curl from --curl-file, arguments, or stdin.
func readStoreInput(opts options, args []string) (string, error) {
	if opts.service != "" {
		return resolveService(defaultStoreDir, opts.service)
	}
	if len(args) == 1 {
		arg := strings.TrimSpace(args[0])
		if !strings.HasPrefix(strings.ToLower(arg), "curl") && serviceNameRE.MatchString(arg) {
			return resolveService(defaultStoreDir, arg)
		}
	}
	return readCurlInput(opts.curlFile, args)
}

func readCurlInput(path string, args []string) (string, error) {
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read cURL file: %w", err)
		}
		return string(data), nil
	}
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	info, err := os.Stdin.Stat()
	if err != nil {
		return "", fmt.Errorf("inspect stdin: %w", err)
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return "", errors.New("provide the copied Portainer exec endpoint cURL command through stdin, --curl-file, or arguments; use portsh -h for instructions")
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	return string(data), nil
}

func createExec(c curlRequest, opts options) (string, error) {
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: opts.insecure}}
	client := &http.Client{Transport: transport, Timeout: opts.timeout}
	req, err := http.NewRequest(http.MethodPost, c.url.String(), bytes.NewReader(c.body))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	copyHeaders(req.Header, c.headers)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("create exec: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", responseError("create exec", resp)
	}
	var result struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode exec response: %w", err)
	}
	if result.ID == "" {
		return "", errors.New("exec response did not contain an Id")
	}
	return result.ID, nil
}

func dialExec(c curlRequest, execID string, opts options) (*websocket.Conn, error) {
	endpointID, err := endpointID(c.url.Path)
	if err != nil {
		return nil, err
	}
	wsURL := &url.URL{Scheme: "wss", Host: c.url.Host, Path: "/api/websocket/exec"}
	if c.url.Scheme == "http" {
		wsURL.Scheme = "ws"
	}
	query := wsURL.Query()
	query.Set("endpointId", endpointID)
	query.Set("id", execID)
	wsURL.RawQuery = query.Encode()

	headers := http.Header{}
	for _, key := range []string{"Cookie", "Origin", "X-CSRF-Token", "Authorization", "X-API-Key"} {
		if value := c.headers.Get(key); value != "" {
			headers.Set(key, value)
		}
	}
	if headers.Get("Origin") == "" {
		headers.Set("Origin", c.url.Scheme+"://"+c.url.Host)
	}
	dialer := websocket.Dialer{HandshakeTimeout: opts.timeout, TLSClientConfig: &tls.Config{InsecureSkipVerify: opts.insecure}}
	conn, resp, err := dialer.Dial(wsURL.String(), headers)
	if err != nil {
		if resp != nil {
			return nil, responseError("connect WebSocket", resp)
		}
		return nil, fmt.Errorf("connect WebSocket: %w", err)
	}
	return conn, nil
}

func attach(c curlRequest, execID string, opts options) error {
	conn, err := dialExec(c, execID, opts)
	if err != nil {
		return err
	}
	defer conn.Close()

	terminalInput := os.Stdin
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		terminalInput, err = os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return fmt.Errorf("open controlling terminal: %w", err)
		}
		defer terminalInput.Close()
	}
	fd := int(terminalInput.Fd())
	var oldState *term.State
	if term.IsTerminal(fd) {
		oldState, err = term.MakeRaw(fd)
		if err != nil {
			return fmt.Errorf("enable raw terminal: %w", err)
		}
		defer term.Restore(fd, oldState)
	}

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	errs := make(chan error, 2)
	go websocketToWriter(conn, os.Stdout, errs)
	go readerToWebsocket(conn, bufio.NewReader(terminalInput), errs)

	select {
	case sig := <-interrupts:
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, sig.String()), time.Now().Add(time.Second))
		return nil
	case err := <-errs:
		if isSessionEnd(err) {
			return nil
		}
		return err
	}
}

// isSessionEnd treats a normal shell exit as success. Portainer drops the WebSocket
// TCP connection without a close handshake when the exec session ends, which the
// client reports as close 1006.
func isSessionEnd(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseAbnormalClosure)
}

func websocketToWriter(conn *websocket.Conn, dst io.Writer, errs chan<- error) {
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			errs <- err
			return
		}
		if kind != websocket.BinaryMessage && kind != websocket.TextMessage {
			continue
		}
		if _, err := dst.Write(data); err != nil {
			errs <- fmt.Errorf("write terminal output: %w", err)
			return
		}
	}
}

func readerToWebsocket(conn *websocket.Conn, src io.Reader, errs chan<- error) {
	buffer := make([]byte, 32*1024)
	for {
		n, err := src.Read(buffer)
		if n > 0 {
			if writeErr := conn.WriteMessage(websocket.BinaryMessage, buffer[:n]); writeErr != nil {
				errs <- fmt.Errorf("write WebSocket: %w", writeErr)
				return
			}
		}
		if err != nil {
			errs <- err
			return
		}
	}
}

func endpointID(path string) (string, error) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "endpoints" && parts[i+1] != "" {
			return parts[i+1], nil
		}
	}
	return "", errors.New("could not find endpoint ID in exec URL")
}

func copyHeaders(dst, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func responseError(action string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	message := strings.TrimSpace(string(body))
	if message == "" {
		return fmt.Errorf("%s: %s", action, resp.Status)
	}
	return fmt.Errorf("%s: %s: %s", action, resp.Status, message)
}

// execPortlogUI hands `portsh ui` to `portlog ui` so both tools edit the same
// ./curls store without duplicating the UI.
func execPortlogUI(args []string) error {
	path, err := exec.LookPath("portlog")
	if err != nil {
		return errors.New("portlog not found in PATH; install it to use the curl editor")
	}
	argv := append([]string{"portlog", "ui"}, args...)
	return syscall.Exec(path, argv, os.Environ())
}

// resolveService reads ./curls/<name>.curl for a stored curl.
func resolveService(dir, name string) (string, error) {
	if !serviceNameRE.MatchString(name) {
		return "", fmt.Errorf("invalid service name %q", name)
	}
	data, err := os.ReadFile(filepath.Join(dir, name+".curl"))
	if err != nil {
		return "", fmt.Errorf("no stored curl for %q: %w", name, err)
	}
	return string(data), nil
}
