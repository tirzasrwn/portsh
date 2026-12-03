package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var (
	idA = strings.Repeat("a", 64)
	idB = strings.Repeat("b", 64)

	execCurlText = `curl 'https://p.local/api/endpoints/1/docker/containers/` + idA + `/exec' -b 'c=1' --data '{"AttachStdout":true}'`
	logsCurlText = `curl 'https://p.local/api/endpoints/1/docker/containers/` + idA + `/logs?stdout=1' -b 'c=1'`
)

func TestContainerSegment(t *testing.T) {
	for _, tc := range []struct{ name, curl, want string }{
		{"exec", execCurlText, idA},
		{"logs", logsCurlText, idA},
		{"none", `curl https://x.local/`, ""},
		{"garbage", "not a curl", ""},
	} {
		if got := containerSegment(tc.curl); got != tc.want {
			t.Errorf("%s: containerSegment = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRewriteContainer(t *testing.T) {
	for _, tc := range []struct{ name, curl string }{
		{"exec", execCurlText},
		{"logs", logsCurlText},
	} {
		got, err := rewriteContainer(tc.curl, idB)
		if err != nil {
			t.Fatalf("%s: rewriteContainer: %v", tc.name, err)
		}
		if !strings.Contains(got, idB) || strings.Contains(got, idA) {
			t.Errorf("%s: rewrite did not swap the id: %s", tc.name, got)
		}
		if _, err := parseCurl(got); err != nil {
			t.Errorf("%s: rewritten curl does not parse: %v", tc.name, err)
		}
	}

	if _, err := rewriteContainer(`curl https://x.local/`, idB); err == nil {
		t.Error("rewriteContainer without a container segment = nil, want error")
	}
}

func TestValidContainerID(t *testing.T) {
	if !validContainerID(idA) {
		t.Error("validContainerID(64 hex) = false")
	}
	for _, bad := range []string{
		idA[:63],
		strings.Repeat("A", 64),
		"logs",
		"",
	} {
		if validContainerID(bad) {
			t.Errorf("validContainerID(%q) = true, want false", bad)
		}
	}
}

func newTestUI(t *testing.T) (*uiServer, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := newUIServer(dir)
	if err != nil {
		t.Fatalf("newUIServer: %v", err)
	}
	return s, dir
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

func uiGet(t *testing.T, s *uiServer, path string) (*http.Response, string) {
	t.Helper()
	ts := httptest.NewServer(s.handler())
	t.Cleanup(ts.Close)
	resp, err := noRedirect.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

func uiPost(t *testing.T, s *uiServer, path string, form url.Values, origin string) *http.Response {
	t.Helper()
	ts := httptest.NewServer(s.handler())
	t.Cleanup(ts.Close)
	req, err := http.NewRequest(http.MethodPost, ts.URL+path+"?t="+s.token, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestHandleListRendersRowsAndCorruptFlag(t *testing.T) {
	s, dir := newTestUI(t)
	if err := writeService(dir, "api", execCurlText+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := writeService(dir, "bad", "not a curl\n"); err != nil {
		t.Fatal(err)
	}

	resp, _ := uiGet(t, s, "/")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token status = %d, want 401", resp.StatusCode)
	}
	resp, body := uiGet(t, s, "/?t="+s.token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if strings.Contains(body, "portlog") {
		t.Error("page still brands itself portlog")
	}
	for _, want := range []string{"api", "bad", "unparseable"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestHandleSaveWritesAndRejects(t *testing.T) {
	s, dir := newTestUI(t)
	if err := writeService(dir, "web", logsCurlText+"\n"); err != nil {
		t.Fatal(err)
	}

	resp := uiPost(t, s, "/save", url.Values{"name": {"api"}, "curl": {execCurlText}}, "")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save status = %d, want 303", resp.StatusCode)
	}
	got, err := readService(dir, "api")
	if err != nil {
		t.Fatalf("saved file: %v", err)
	}
	if _, err := parseCurl(got); err != nil {
		t.Errorf("saved curl does not parse: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "api.curl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}

	for _, form := range []url.Values{
		{"name": {"Bad Name"}, "curl": {execCurlText}},
		{"name": {"api"}, "curl": {"nope"}, "original": {"api"}},
	} {
		if resp := uiPost(t, s, "/save", form, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("save %v status = %d, want 400", form.Get("name"), resp.StatusCode)
		}
	}

	before, _ := readService(dir, "web")
	resp = uiPost(t, s, "/save", url.Values{"name": {"web"}, "original": {"api"}, "curl": {execCurlText}}, "")
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("collision status = %d, want 409", resp.StatusCode)
	}
	after, _ := readService(dir, "web")
	if after != before {
		t.Error("collision overwrote the other service")
	}
}

func TestHandleSaveAppliesContainerID(t *testing.T) {
	idC := strings.Repeat("c", 64)
	s, dir := newTestUI(t)
	if err := writeService(dir, "api", execCurlText+"\n"); err != nil {
		t.Fatal(err)
	}

	resp := uiPost(t, s, "/save", url.Values{
		"name": {"api"}, "original": {"api"}, "curl": {execCurlText}, "container": {idB},
	}, "")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	got, _ := readService(dir, "api")
	if !strings.Contains(got, idB) {
		t.Errorf("container id not rewritten: %s", got)
	}

	pasted := logsCurlText
	resp = uiPost(t, s, "/save", url.Values{
		"name": {"api"}, "original": {"api"}, "curl": {pasted}, "container": {idB},
	}, "")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("paste status = %d, want 303", resp.StatusCode)
	}
	got, _ = readService(dir, "api")
	if strings.Contains(got, idB) || !strings.Contains(got, idC) && !strings.Contains(got, idA) {
		t.Errorf("stale container field was applied to a pasted curl: %s", got)
	}

	resp = uiPost(t, s, "/save", url.Values{
		"name": {"api"}, "original": {"api"}, "curl": {execCurlText}, "container": {"short"},
	}, "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("short container id status = %d, want 400", resp.StatusCode)
	}
}

func TestSameOriginRequiredForPost(t *testing.T) {
	s, _ := newTestUI(t)
	resp := uiPost(t, s, "/save", url.Values{"name": {"api"}, "curl": {execCurlText}}, "http://evil.local")
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin POST status = %d, want 403", resp.StatusCode)
	}
}

func TestNormalizeUIAddr(t *testing.T) {
	ok := map[string]string{
		"":               "127.0.0.1:0",
		"8080":           "127.0.0.1:8080",
		"localhost:9":    "localhost:9",
		"127.0.0.1:9":    "127.0.0.1:9",
		"127.5.6.7:1234": "127.5.6.7:1234",
	}
	for in, want := range ok {
		got, err := normalizeUIAddr(in)
		if err != nil {
			t.Errorf("normalizeUIAddr(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("normalizeUIAddr(%q) = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"8.8.8.8:80", "example.com:80", "127.0.0.1:x", "::1"} {
		if _, err := normalizeUIAddr(bad); err == nil {
			t.Errorf("normalizeUIAddr(%q) = nil error, want error", bad)
		}
	}
}

func TestHandleDeleteAndGitignore(t *testing.T) {
	s, dir := newTestUI(t)
	if err := writeService(dir, "api", execCurlText); err != nil {
		t.Fatal(err)
	}
	if resp := uiPost(t, s, "/delete", url.Values{"name": {"api"}}, ""); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("delete status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Error("file still exists after delete")
	}
	if resp := uiPost(t, s, "/delete", url.Values{"name": {"Bad Name"}}, ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad name status = %d, want 400", resp.StatusCode)
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	runGit(t, root, "init", "-q")
	gs, err := newUIServer(filepath.Join(root, "curls"))
	if err != nil {
		t.Fatal(err)
	}
	if resp := uiPost(t, gs, "/gitignore", url.Values{}, ""); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("gitignore status = %d, want 303", resp.StatusCode)
	}
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "curls/") {
		t.Errorf(".gitignore missing curls/: %s", data)
	}
}
