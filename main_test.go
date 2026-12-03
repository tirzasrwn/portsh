package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/gorilla/websocket"
)

func TestIsSessionEnd(t *testing.T) {
	for _, err := range []error{
		io.EOF,
		io.ErrUnexpectedEOF,
		&websocket.CloseError{Code: websocket.CloseNormalClosure},
		&websocket.CloseError{Code: websocket.CloseGoingAway},
		&websocket.CloseError{Code: websocket.CloseAbnormalClosure},
	} {
		if !isSessionEnd(err) {
			t.Errorf("isSessionEnd(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		errors.New("boom"),
		&websocket.CloseError{Code: websocket.CloseProtocolError},
	} {
		if isSessionEnd(err) {
			t.Errorf("isSessionEnd(%v) = true, want false", err)
		}
	}
}

func TestResolveService(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	want := "curl 'https://h/api/endpoints/2/docker/containers/abc/exec' -X POST\n"
	if err := os.WriteFile(filepath.Join(dir, "api-exec.curl"), []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveService(dir, "api-exec"); err != nil || got != want {
		t.Errorf("resolveService = %q, %v", got, err)
	}
	for _, bad := range []string{"../x", "A", "a/b", ""} {
		if _, err := resolveService(dir, bad); err == nil {
			t.Errorf("resolveService(%q) succeeded, want an error", bad)
		}
	}
	if _, err := resolveService(dir, "missing"); err == nil {
		t.Error("resolveService(missing) succeeded, want an error")
	}
}
