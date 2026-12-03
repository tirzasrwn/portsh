package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestDeriveExecFromLogsCurl(t *testing.T) {
	raw := `curl 'https://h/api/endpoints/2/docker/containers/abc/logs?tail=100&timestamps=0' -H 'X-CSRF-Token: t' -b 'portainer_api_key=k'`
	c, err := parseCurl(raw)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	got, err := deriveExec(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got.url.Path, "/containers/abc/exec") {
		t.Errorf("path = %q", got.url.Path)
	}
	if got.url.RawQuery != "" {
		t.Errorf("logs query kept: %q", got.url.RawQuery)
	}
	var body map[string]any
	if err := json.Unmarshal(got.body, &body); err != nil {
		t.Fatalf("body not JSON: %v", err)
	}
	if stdin, _ := body["AttachStdin"].(bool); !stdin {
		t.Error("AttachStdin should be true for an interactive shell")
	}
}

func TestDeriveExecKeepsExecCurl(t *testing.T) {
	raw := `curl 'https://h/api/endpoints/2/docker/containers/abc/exec' -X POST -H 'X-CSRF-Token: t' -b 'portainer_api_key=k' --data '{"Cmd":["bash"],"Tty":true}'`
	c, err := parseCurl(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := deriveExec(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got.body), "bash") || !strings.HasSuffix(got.url.Path, "/exec") {
		t.Errorf("exec curl changed: %q %s", got.url.Path, got.body)
	}
}

func TestParseCurlRejectsUnknownContainerPath(t *testing.T) {
	raw := `curl 'https://h/api/endpoints/2/docker/containers/abc/start' -H 'X-CSRF-Token: t' -b 'portainer_api_key=k'`
	if _, err := parseCurl(raw); err == nil {
		t.Error("non-container path accepted")
	}
}

func TestCreateExecSetsJSONContentType(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"Id":"exec1"}`)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL + "/api/endpoints/2/docker/containers/abc/exec")
	if err != nil {
		t.Fatal(err)
	}
	c := curlRequest{url: u, headers: http.Header{}, body: defaultExecBody()}
	if _, err := createExec(c, options{timeout: 5 * time.Second}); err != nil {
		t.Fatalf("createExec: %v", err)
	}
	if got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
}

func TestDeriveExecTrimsTrailingSlash(t *testing.T) {
	raw := `curl 'https://h/api/endpoints/2/docker/containers/abc/logs/?tail=5' -H 'X-CSRF-Token: t' -b 'portainer_api_key=k'`
	c, err := parseCurl(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := deriveExec(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got.url.Path, "/containers/abc/exec") {
		t.Errorf("path = %q", got.url.Path)
	}
}

func TestStoredInsecureWarning(t *testing.T) {
	cases := []struct {
		stored, flag bool
		want         bool
	}{
		{false, false, false},
		{false, true, false},
		{true, true, false},
		{true, false, true},
	}
	for _, c := range cases {
		got := storedInsecureWarning(c.stored, c.flag) != ""
		if got != c.want {
			t.Errorf("stored=%v flag=%v: warning=%v, want %v", c.stored, c.flag, got, c.want)
		}
	}
}

func TestReadStoreInputReportsMissingService(t *testing.T) {
	_, err := readStoreInput(options{}, []string{"typo"})
	if err == nil || !strings.Contains(err.Error(), "no stored curl") {
		t.Errorf("err = %v, want a no-stored-curl error", err)
	}
}
