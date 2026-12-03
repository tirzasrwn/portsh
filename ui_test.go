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
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
		{"continuation", "curl https://p.local/api/endpoints/1/docker/containers/" + idA + "/logs \\\n  -b 'c=1'"},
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

// TestRewriteContainerKeepsHeaderPathUntouched pins the URL-word rewrite: a
// header that repeats the container path must not be mistaken for the URL.
func TestRewriteContainerKeepsHeaderPathUntouched(t *testing.T) {
	path := "/api/endpoints/1/docker/containers/" + idA + "/exec"
	curlText := `curl -H 'Referer: https://p.local` + path + `' 'https://p.local` + path + `' -b 'c=1' --data '{"AttachStdout":true}'`

	got, err := rewriteContainer(curlText, idB)
	if err != nil {
		t.Fatalf("rewriteContainer: %v", err)
	}
	if !strings.Contains(got, "Referer: https://p.local"+path) {
		t.Errorf("referer header was rewritten: %s", got)
	}
	if !strings.Contains(got, "'https://p.local/api/endpoints/1/docker/containers/"+idB+"/exec'") {
		t.Errorf("URL was not rewritten: %s", got)
	}
}

// TestRewriteContainerSkipsDataAsciiOperand keeps urlTokenIndex in sync with
// parseCurl: a --data-ascii operand that looks like a URL must not win.
func TestRewriteContainerSkipsDataAsciiOperand(t *testing.T) {
	path := "/api/endpoints/1/docker/containers/" + idA + "/logs"
	curlText := `curl 'https://p.local` + path + `' --data-ascii 'https://p.local` + path + `'`
	got, err := rewriteContainer(curlText, idB)
	if err != nil {
		t.Fatalf("rewriteContainer: %v", err)
	}
	if !strings.Contains(got, "'https://p.local/api/endpoints/1/docker/containers/"+idB+"/logs'") {
		t.Errorf("URL was not rewritten: %s", got)
	}
	if !strings.Contains(got, "--data-ascii 'https://p.local"+path+"'") {
		t.Errorf("--data-ascii operand was rewritten: %s", got)
	}
}

// TestRewriteContainerPercentEncodedPath pins the decoded-path vs encoded-text
// mismatch: the stored curl holds the escaped form, url.Path the decoded one.
func TestRewriteContainerPercentEncodedPath(t *testing.T) {
	u := &url.URL{
		Scheme: "https",
		Host:   "p.local",
		Path:   "/api/endpoints/1/docker/containers/abc def/exec",
	}
	curlText := `curl 'https://p.local` + u.EscapedPath() + `' -b 'c=1' --data '{"AttachStdout":true}'`

	got, err := rewriteContainer(curlText, idB)
	if err != nil {
		t.Fatalf("rewriteContainer: %v", err)
	}
	if !strings.Contains(got, idB) {
		t.Errorf("rewrite did not swap the container: %s", got)
	}
	if _, err := parseCurl(got); err != nil {
		t.Errorf("rewritten curl does not parse: %v", err)
	}
}

// TestRewriteContainerOperandForms pins that the raw URL operand is rewritten
// in place, so quoting, shell escapes, continuations and non-canonical text
// survive, and only the token parseCurl picked as the URL is touched.
func TestRewriteContainerOperandForms(t *testing.T) {
	base := "https://p.local/api/endpoints/1/docker/containers/" + idA
	body := ` --data '{"AttachStdout":true}'`

	t.Run("quoted then continuation backslash", func(t *testing.T) {
		curlText := "curl '" + base + `/exec'\` + "\n  -b 'c=1'" + body
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		want := "'https://p.local/api/endpoints/1/docker/containers/" + idB + "/exec'\\\n"
		if !strings.Contains(got, want) {
			t.Errorf("quoting/continuation changed: %q", got)
		}
	})

	t.Run("escaped query mark", func(t *testing.T) {
		curlText := `curl https://p.local/api/endpoints/1/docker/containers/` + idA + `/logs\?stdout=1`
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		want := "containers/" + idB + `/logs\?stdout=1`
		if !strings.Contains(got, want) {
			t.Errorf("escape not preserved: %q", got)
		}
	})

	t.Run("referer flag before URL", func(t *testing.T) {
		curlText := `curl -e '` + base + `/exec' '` + base + `/exec' -b 'c=1'` + body
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		if !strings.Contains(got, "-e '"+base+"/exec'") {
			t.Errorf("referer flag value was rewritten: %q", got)
		}
		if !strings.Contains(got, "'https://p.local/api/endpoints/1/docker/containers/"+idB+"/exec'") {
			t.Errorf("URL was not rewritten: %q", got)
		}
	})

	t.Run("two URLs last wins", func(t *testing.T) {
		curlText := `curl '` + base + `/logs' '` + base + `/exec'` + body
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		if !strings.Contains(got, "'"+base+"/logs'") {
			t.Errorf("first URL was rewritten: %q", got)
		}
		if !strings.Contains(got, "'https://p.local/api/endpoints/1/docker/containers/"+idB+"/exec'") {
			t.Errorf("last URL was not rewritten: %q", got)
		}
	})

	t.Run("raw UTF-8", func(t *testing.T) {
		curlText := `curl 'https://p.local/api/endpoints/1/docker/containers/café/exec'` + body
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		if !strings.Contains(got, "/containers/"+idB+"/exec") {
			t.Errorf("container not rewritten: %q", got)
		}
	})
}

// TestRewriteContainerANSIQuoting pins that $'...' bodies are one shell word
// and are copied byte-for-byte while only the URL container changes.
func TestRewriteContainerANSIQuoting(t *testing.T) {
	urlPart := `'https://p.local/api/endpoints/1/docker/containers/` + idA + `/logs'`

	t.Run("spaces", func(t *testing.T) {
		body := `$'a b'`
		curlText := "curl " + urlPart + " --data-raw " + body
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		if !strings.Contains(got, "containers/"+idB+"/logs") {
			t.Errorf("container not rewritten: %q", got)
		}
		if !strings.Contains(got, "--data-raw "+body) {
			t.Errorf("ANSI-C body changed: %q", got)
		}
	})

	t.Run("escaped apostrophe", func(t *testing.T) {
		body := `$'{"q":"it\'s"}'`
		curlText := "curl " + urlPart + " --data-raw " + body
		if _, err := parseCurl(curlText); err != nil {
			// curl.go on this branch predates ANSI-C decoding; the merged tree
			// (and TestShellTokenSpansANSIQuoting below) covers this locally.
			t.Skipf("parseCurl cannot decode ANSI-C here: %v", err)
		}
		got, err := rewriteContainer(curlText, idB)
		if err != nil {
			t.Fatalf("rewriteContainer: %v", err)
		}
		if !strings.Contains(got, "containers/"+idB+"/logs") {
			t.Errorf("container not rewritten: %q", got)
		}
		if !strings.Contains(got, "--data-raw "+body) {
			t.Errorf("ANSI-C body changed: %q", got)
		}
	})
}

// TestShellTokenSpansANSIQuoting pins the scanner itself: an escaped
// apostrophe must not close the $'...' span early.
func TestShellTokenSpansANSIQuoting(t *testing.T) {
	body := `$'{"q":"it\'s"}'`
	curlText := `curl 'https://p.local/api/endpoints/1/docker/containers/` + idA + `/logs' --data-raw ` + body
	spans, err := shellTokenSpans(curlText)
	if err != nil {
		t.Fatalf("shellTokenSpans: %v", err)
	}
	if len(spans) != 4 {
		t.Fatalf("got %d spans, want 4: %v", len(spans), spans)
	}
	if got := curlText[spans[3].start:spans[3].end]; got != body {
		t.Errorf("ANSI-C span = %q, want %q", got, body)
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
	if strings.Contains(got, idB) || !strings.Contains(got, idA) {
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
		"127.0.0.1:0":    "127.0.0.1:0",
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
	for _, bad := range []string{"8.8.8.8:80", "example.com:80", "127.0.0.1:x", "::1", "127.0.0.1:99999", "127.0.0.1:65536"} {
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

func TestRequireTokenRejectsWrongToken(t *testing.T) {
	s, _ := newTestUI(t)
	if resp, _ := uiGet(t, s, "/?t=deadbeef"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token status = %d, want 401", resp.StatusCode)
	}
}

// TestHandleSaveSerializesConcurrentCreates pins the mutex around the
// check-then-write: exactly one concurrent create may win, the rest get 409.
func TestHandleSaveSerializesConcurrentCreates(t *testing.T) {
	s, dir := newTestUI(t)
	ts := httptest.NewServer(s.handler())
	t.Cleanup(ts.Close)

	const n = 8
	var created atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			form := url.Values{"name": {"api"}, "curl": {execCurlText}}
			resp, err := noRedirect.PostForm(ts.URL+"/save?t="+s.token, form)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusSeeOther {
				created.Add(1)
			} else if resp.StatusCode != http.StatusConflict {
				t.Errorf("status = %d, want 303 or 409", resp.StatusCode)
			}
		}()
	}
	wg.Wait()

	if got := created.Load(); got != 1 {
		t.Errorf("%d concurrent creates succeeded, want 1", got)
	}
	got, err := readService(dir, "api")
	if err != nil || !strings.Contains(got, idA) {
		t.Errorf("stored curl damaged: %q, %v", got, err)
	}
}

func TestHandleDeleteSerializesConcurrentDeletes(t *testing.T) {
	s, dir := newTestUI(t)
	if err := writeService(dir, "api", execCurlText); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.handler())
	t.Cleanup(ts.Close)

	const n = 6
	var deleted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := noRedirect.PostForm(ts.URL+"/delete?t="+s.token, url.Values{"name": {"api"}})
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusSeeOther:
				deleted.Add(1)
			case http.StatusInternalServerError:
			default:
				t.Errorf("delete status = %d, want 303 or 500", resp.StatusCode)
			}
		}()
	}
	wg.Wait()

	if got := deleted.Load(); got != 1 {
		t.Errorf("%d concurrent deletes succeeded, want 1", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Error("file still exists after concurrent deletes")
	}
}

func TestHandleGitignoreSerializesConcurrentAppends(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	runGit(t, root, "init", "-q")
	const existing = "keepme\n"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newUIServer(filepath.Join(root, "curls"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.handler())
	t.Cleanup(ts.Close)

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := noRedirect.PostForm(ts.URL+"/gitignore?t="+s.token, url.Values{})
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusSeeOther {
				t.Errorf("gitignore status = %d, want 303", resp.StatusCode)
			}
		}()
	}
	wg.Wait()

	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), existing) {
		t.Errorf("existing .gitignore content lost: %q", data)
	}
	if got := strings.Count(string(data), "curls/"); got != 1 {
		t.Errorf("curls/ appears %d times, want 1: %q", got, data)
	}
}

func TestOpenInBrowserRunsOpenerAndReportsMissing(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "opened")
	bin := filepath.Join(dir, "xdg-open")
	// Plain redirection truncates first; the poll below waits for the content,
	// not merely for the file, so the empty window is not a false positive.
	script := "#!/bin/sh\nprintf '%s' \"$1\" > \"$PORT_UI_MARKER\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("PORT_UI_MARKER", marker)

	const target = "http://127.0.0.1:1/?t=x"
	if err := openInBrowser(target); err != nil {
		t.Fatalf("openInBrowser: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(marker)
		if err == nil && string(b) == target {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("opener marker = %q, want %q", b, target)
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Setenv("PATH", t.TempDir())
	if err := openInBrowser(target); err == nil {
		t.Error("openInBrowser with no opener = nil, want error")
	}
}

// TestOpenInBrowserStartError pins that a found-but-unrunnable opener surfaces
// the Start error instead of pretending the browser opened.
func TestOpenInBrowserStartError(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "xdg-open")
	// Executable bit set, but no shebang: LookPath finds it, execve fails.
	if err := os.WriteFile(bin, []byte("not a script\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if err := openInBrowser("http://127.0.0.1:1/?t=x"); err == nil {
		t.Error("openInBrowser with an unrunnable opener = nil, want Start error")
	}
}
