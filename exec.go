package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/gorilla/websocket"
)

// streamCommand copies the exec session output to dst until the session ends.
// A clean end returns nil; any other read error is returned so the caller does
// not report a successful exit code for a dropped connection.
// It sets no read deadline on purpose: a fixed one aborts legitimate silent
// commands, so a genuinely stalled server waits until the human interrupts.
func streamCommand(conn *websocket.Conn, dst io.Writer) error {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if isSessionEnd(err) {
				return nil
			}
			return fmt.Errorf("read command output: %w", err)
		}
		if _, err := dst.Write(data); err != nil {
			return fmt.Errorf("write command output: %w", err)
		}
	}
}

// rewriteExecBody swaps the exec request body for a non-interactive shell command.
func rewriteExecBody(raw []byte, command string) ([]byte, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, errors.New("command is empty")
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("decode exec body: %w", err)
	}
	body["Cmd"] = []string{"/bin/sh", "-c", command}
	// TTY merges stderr into stdout; Portainer's exec websocket drops stderr on non-TTY streams.
	body["Tty"] = true
	body["AttachStdin"] = false
	body["AttachStdout"] = true
	body["AttachStderr"] = true
	return json.Marshal(body)
}

func execURL(c curlRequest, execID string) *url.URL {
	u := *c.url
	path := strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/exec")
	if i := strings.LastIndex(path, "/containers/"); i >= 0 {
		path = path[:i]
	}
	u.Path = path + "/exec/" + execID + "/json"
	return &u
}

func inspectExitCode(c curlRequest, execID string, opts options) (int, error) {
	u := execURL(c, execID)
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, fmt.Errorf("create inspect request: %w", err)
	}
	copyHeaders(req.Header, c.headers)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: opts.insecure}}, Timeout: opts.timeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("inspect exec: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, responseError("inspect exec", resp)
	}
	var result struct {
		ExitCode int
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, fmt.Errorf("decode inspect response: %w", err)
	}
	return result.ExitCode, nil
}

func runCommand(c curlRequest, execID string, opts options) (int, error) {
	conn, err := dialExec(c, execID, opts)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if err := streamCommand(conn, os.Stdout); err != nil {
		return 0, err
	}
	return inspectExitCode(c, execID, opts)
}

// defaultExecBody is the interactive shell request used when the stored curl
// is a logs request and portsh has to derive the exec request.
func defaultExecBody() []byte {
	return []byte(`{"Cmd":["/bin/sh"],"Tty":true,"AttachStdin":true,"AttachStdout":true,"AttachStderr":true}`)
}

// deriveExec turns a logs curl into the exec request for the same container.
func deriveExec(c curlRequest) (curlRequest, error) {
	switch {
	case isContainerExecPath(c.url.Path):
		return c, nil
	case isContainerLogsPath(c.url.Path):
		c.url.Path = strings.TrimSuffix(strings.TrimSuffix(c.url.Path, "/"), "/logs") + "/exec"
		c.url.RawQuery = ""
		c.body = defaultExecBody()
		return c, nil
	default:
		return curlRequest{}, errors.New("URL is not a Portainer container endpoint (logs or exec)")
	}
}
