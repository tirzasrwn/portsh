package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRewriteExecBody(t *testing.T) {
	body, err := rewriteExecBody([]byte(`{"Cmd":["bash"],"Tty":false,"AttachStdin":true,"AttachStdout":true,"User":"root"}`), "ls -la /app")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cmd          []string
		Tty          bool
		AttachStdin  bool
		AttachStdout bool
		User         string
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Cmd, "\x00") != "/bin/sh\x00-c\x00ls -la /app" {
		t.Fatalf("Cmd = %q", got.Cmd)
	}
	if !got.Tty || got.AttachStdin || !got.AttachStdout || got.User != "root" {
		t.Fatalf("unexpected body: %+v", got)
	}
}

func TestExecURL(t *testing.T) {
	c, err := parseCurl("curl -X POST 'https://portainer:9443/api/endpoints/3/docker/v1.41/containers/abc/exec' -d '{}'")
	if err != nil {
		t.Fatal(err)
	}
	if got := execURL(c, "xyz").String(); got != "https://portainer:9443/api/endpoints/3/docker/v1.41/exec/xyz/json" {
		t.Fatalf("execURL = %q", got)
	}
}

func TestRewriteExecBodyRejectsEmptyCommand(t *testing.T) {
	if _, err := rewriteExecBody([]byte(`{}`), "  "); err == nil {
		t.Fatal("want error")
	}
}

func dialTestWebsocket(t *testing.T, srvURL string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srvURL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestStreamCommandCleanClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.WriteMessage(websocket.TextMessage, []byte("hello"))
		conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	}))
	defer srv.Close()

	conn := dialTestWebsocket(t, srv.URL)
	defer conn.Close()
	var dst strings.Builder
	if err := streamCommand(conn, &dst); err != nil {
		t.Fatalf("streamCommand: %v", err)
	}
	if dst.String() != "hello" {
		t.Fatalf("output = %q, want hello", dst.String())
	}
}

func TestStreamCommandAbruptCloseErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.WriteMessage(websocket.TextMessage, []byte("partial"))
		conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "boom"))
	}))
	defer srv.Close()

	conn := dialTestWebsocket(t, srv.URL)
	defer conn.Close()
	if err := streamCommand(conn, io.Discard); err == nil {
		t.Fatal("streamCommand returned nil for an abrupt close")
	}
}

func TestRunCommandAbruptCloseReturnsError(t *testing.T) {
	var inspectHit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/websocket/exec":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			conn.WriteMessage(websocket.TextMessage, []byte("partial"))
			conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "boom"))
		case "/api/endpoints/2/docker/exec/exec1/json":
			inspectHit.Store(true)
			io.WriteString(w, `{"ExitCode":7}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL + "/api/endpoints/2/docker/containers/abc/exec")
	if err != nil {
		t.Fatal(err)
	}
	c := curlRequest{url: u, headers: http.Header{}}
	code, err := runCommand(c, "exec1", options{timeout: 5 * time.Second})
	if err == nil {
		t.Fatal("runCommand returned nil for an abrupt close")
	}
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if inspectHit.Load() {
		t.Fatal("inspect endpoint was hit after an abrupt close")
	}
}

func TestRunCommandCleanCloseReturnsExitCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/websocket/exec":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			conn.WriteMessage(websocket.TextMessage, []byte("done"))
			conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		case "/api/endpoints/2/docker/exec/exec1/json":
			io.WriteString(w, `{"ExitCode":7}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL + "/api/endpoints/2/docker/containers/abc/exec")
	if err != nil {
		t.Fatal(err)
	}
	c := curlRequest{url: u, headers: http.Header{}}
	code, err := runCommand(c, "exec1", options{timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	if code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
}
