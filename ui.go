package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed ui.html
var uiHTML string

var (
	containerPath = regexp.MustCompile(`/containers/[^/?#]+`)
	fullIDRE      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// validContainerID accepts a full 64-hex Docker container id only.
func validContainerID(s string) bool {
	return fullIDRE.MatchString(s)
}

// containerSegment returns the literal container segment from a stored curl.
func containerSegment(curlText string) string {
	req, err := parseCurl(curlText)
	if err != nil {
		return ""
	}
	loc := containerPath.FindStringIndex(req.url.Path)
	if loc == nil {
		return ""
	}
	return strings.TrimPrefix(req.url.Path[loc[0]:loc[1]], "/containers/")
}

// rewriteContainer swaps the container id in the curl's URL. It targets the
// exact word parseCurl chose as the URL (last URL wins, flag operands skipped)
// and replaces only the container segment inside that raw word, so quoting,
// continuations, shell escapes and non-canonical text stay intact.
func rewriteContainer(curlText, id string) (string, error) {
	req, err := parseCurl(curlText)
	if err != nil {
		return "", err
	}
	if containerPath.FindStringIndex(req.url.Path) == nil {
		return "", errors.New("curl has no container in its path")
	}
	words, err := shellWords(curlText)
	if err != nil {
		return "", err
	}
	spans, err := shellTokenSpans(curlText)
	if err != nil {
		return "", err
	}
	if len(words) != len(spans) {
		return "", errors.New("cannot locate the URL in the curl")
	}
	idx := urlTokenIndex(words)
	if idx < 0 {
		return "", errors.New("cannot locate the URL in the curl")
	}
	span := spans[idx]
	raw := curlText[span.start:span.end]
	replaced, ok := replaceRawContainer(raw, id)
	if !ok {
		return "", errors.New("cannot locate the URL in the curl")
	}
	return curlText[:span.start] + replaced + curlText[span.end:], nil
}

// urlTokenIndex mirrors parseCurl's flag consumption and returns the index of
// the word parseCurl keeps as the URL (the last one), or -1. Keep the flag list
// in sync with parseCurl in curl.go.
func urlTokenIndex(words []string) int {
	url := -1
	for i := 0; i < len(words); i++ {
		switch words[i] {
		case "-H", "--header", "-b", "--cookie", "--data", "--data-raw", "--data-binary", "--data-ascii", "-d",
			"-X", "--request", "-A", "--user-agent", "-e", "--referer":
			i++ // operand, consumed exactly like parseCurl
		default:
			if strings.HasPrefix(words[i], "http://") || strings.HasPrefix(words[i], "https://") {
				url = i
			}
		}
	}
	return url
}

// replaceRawContainer swaps the segment after the first "/containers/" inside
// one raw URL word. The rest of the word is copied untouched.
func replaceRawContainer(raw, id string) (string, bool) {
	const marker = "/containers/"
	i := strings.Index(raw, marker)
	if i < 0 {
		return "", false
	}
	start := i + len(marker)
	end := strings.IndexAny(raw[start:], "/?#")
	if end < 0 {
		return "", false
	}
	end += start
	if end == start {
		return "", false
	}
	return raw[:start] + id + raw[end:], true
}

// shellSpan is the byte range of one shell word in the raw curl text.
type shellSpan struct {
	start, end int
}

// shellTokenSpans returns the byte range of every word, using the same quoting
// and escaping rules as shellWords (including ANSI-C $'...') so the indices
// line up.
func shellTokenSpans(input string) ([]shellSpan, error) {
	var spans []shellSpan
	start := -1
	quote := byte(0)
	ansi := false
	escaped := false
	begin := func(i int) {
		if start < 0 {
			start = i
		}
	}
	for i := 0; i < len(input); i++ {
		c := input[i]
		if escaped {
			escaped = false
			continue
		}
		if ansi {
			switch c {
			case '\\':
				escaped = true
			case '\'':
				ansi = false
			}
			continue
		}
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			}
			continue
		}
		if quote == '"' {
			if c == '"' {
				quote = 0
			} else if c == '\\' {
				escaped = true
			}
			continue
		}
		switch {
		case c == '$' && i+1 < len(input) && input[i+1] == '\'':
			begin(i)
			ansi = true
			i++ // the opening quote is part of the ANSI-C string
		case c == '\\':
			begin(i)
			escaped = true
		case c == '\'' || c == '"':
			begin(i)
			quote = c
		case isShellSpace(c):
			if start >= 0 {
				spans = append(spans, shellSpan{start, i})
				start = -1
			}
		default:
			begin(i)
		}
	}
	if escaped {
		return nil, errors.New("unfinished escape sequence")
	}
	if quote != 0 || ansi {
		return nil, errors.New("unterminated quote")
	}
	if start >= 0 {
		spans = append(spans, shellSpan{start, len(input)})
	}
	return spans, nil
}

func isShellSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

type uiServer struct {
	dir   string
	token string
	tpl   *template.Template
	// mu serialises read-modify-write of the store between requests.
	mu sync.Mutex
}

func newUIServer(dir string) (*uiServer, error) {
	tpl, err := template.New("ui").Parse(uiHTML)
	if err != nil {
		return nil, err
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return &uiServer{dir: dir, token: hex.EncodeToString(b[:]), tpl: tpl}, nil
}

func (s *uiServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleList)
	mux.HandleFunc("/save", s.handleSave)
	mux.HandleFunc("/delete", s.handleDelete)
	mux.HandleFunc("/gitignore", s.handleGitignore)
	return s.requireToken(mux)
}

// requireToken accepts the per-run token in the query string (setting a cookie)
// or in the cookie it set earlier. Mutations from a foreign origin are refused.
func (s *uiServer) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !uiSameOrigin(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if t := r.URL.Query().Get("t"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
			http.SetCookie(w, &http.Cookie{
				Name:     "portsh_ui",
				Value:    s.token,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie("portsh_ui"); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

func uiSameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return u.Host == r.Host
}

type serviceRow struct {
	Name      string
	Host      string
	Path      string
	Container string
	Updated   string
	UpdatedAt string
	ModTime   time.Time
	Corrupt   bool
	Curl      string
}

type listPage struct {
	Token      string
	StorePath  string
	Rows       []serviceRow
	GitWarn    bool
	GitRelPath string
}

func (s *uiServer) handleList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	names, err := listServices(s.dir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page := listPage{Token: s.token}
	if abs, err := filepath.Abs(s.dir); err == nil {
		page.StorePath = abs
	}
	if st, ok := gitStoreStatus(s.dir); ok && !st.Ignored {
		page.GitWarn = true
		page.GitRelPath = filepath.ToSlash(st.RelPath) + "/"
	}
	for _, name := range names {
		text, err := readService(s.dir, name)
		if err != nil {
			continue
		}
		row := serviceRow{Name: name, Curl: text}
		if fi, err := os.Stat(filepath.Join(s.dir, name+".curl")); err == nil {
			row.Updated = relTime(fi.ModTime(), time.Now())
			row.UpdatedAt = fi.ModTime().Format("2006-01-02 15:04")
			row.ModTime = fi.ModTime()
		}
		if req, err := parseCurl(text); err != nil {
			row.Corrupt = true
		} else {
			row.Host = req.url.Host
			row.Path = req.url.Path
			row.Container = containerSegment(text)
		}
		page.Rows = append(page.Rows, row)
	}
	sort.SliceStable(page.Rows, func(i, j int) bool {
		return page.Rows[i].ModTime.After(page.Rows[j].ModTime)
	})
	s.render(w, http.StatusOK, "page", page)
}

func (s *uiServer) handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	original := strings.TrimSpace(r.PostFormValue("original"))
	text := r.PostFormValue("curl")
	container := strings.TrimSpace(r.PostFormValue("container"))

	status, err := func() (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.save(name, original, text, container)
	}()
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	http.Redirect(w, r, "/?t="+s.token, http.StatusSeeOther)
}

// save validates and writes one service. Callers hold s.mu: the existence
// check and the write must be atomic against another request.
func (s *uiServer) save(name, original, text, container string) (int, error) {
	if !validServiceName(name) {
		return http.StatusBadRequest, errors.New("invalid service name; use lowercase letters, digits, dot, dash, underscore")
	}
	if name != original {
		if _, err := readService(s.dir, name); err == nil {
			return http.StatusConflict, fmt.Errorf("%q already exists; delete it first or edit that service", name)
		}
	}
	if _, err := parseCurl(text); err != nil {
		return http.StatusBadRequest, fmt.Errorf("invalid curl: %w", err)
	}
	baseline := ""
	if original != "" {
		baseline, _ = readService(s.dir, original)
	}
	text, err := s.applyContainerField(baseline, text, container)
	if err != nil {
		return http.StatusBadRequest, err
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := writeService(s.dir, name, text); err != nil {
		return http.StatusInternalServerError, err
	}
	return http.StatusSeeOther, nil
}

func (s *uiServer) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if !validServiceName(name) {
		http.Error(w, "invalid service name", http.StatusBadRequest)
		return
	}
	err := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return deleteService(s.dir, name)
	}()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/?t="+s.token, http.StatusSeeOther)
}

// handleGitignore appends the store's repo-relative path to the top-level
// .gitignore. It only runs when the human clicks the button.
func (s *uiServer) handleGitignore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var st gitStore
	var ok bool
	err := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		var err error
		st, ok = gitStoreStatus(s.dir)
		if ok {
			err = appendGitignore(st.TopLevel, st.RelPath)
		}
		return err
	}()
	if !ok {
		http.Error(w, "not inside a git repository", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/?t="+s.token, http.StatusSeeOther)
}

// applyContainerField rewrites the curl to a new container id only when the
// textarea still holds the stored curl's container segment. A pasted curl wins
// over a stale field.
func (s *uiServer) applyContainerField(baseline, text, container string) (string, error) {
	if container == "" {
		return text, nil
	}
	storedSeg := containerSegment(baseline)
	if containerSegment(text) != storedSeg {
		return text, nil
	}
	if container == storedSeg {
		return text, nil
	}
	if !validContainerID(container) {
		return "", errors.New("container must be a full 64-character lowercase hex id")
	}
	rewritten, err := rewriteContainer(text, container)
	if err != nil {
		return "", err
	}
	if _, err := parseCurl(rewritten); err != nil {
		return "", fmt.Errorf("rewritten curl is invalid: %w", err)
	}
	return rewritten, nil
}

func (s *uiServer) render(w http.ResponseWriter, status int, tmpl string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = s.tpl.ExecuteTemplate(w, tmpl, data)
}

// relTime renders a file age for the table: minutes, hours, days, then a date.
func relTime(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}

// normalizeUIAddr accepts a bare port, localhost, or a 127.0.0.0/8 literal.
func normalizeUIAddr(addr string) (string, error) {
	if addr == "" {
		return "127.0.0.1:0", nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		if p, perr := strconv.Atoi(addr); perr == nil && p >= 0 && p <= 65535 {
			return "127.0.0.1:" + addr, nil
		}
		return "", fmt.Errorf("invalid -addr %q: use host:port or a port", addr)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 0 || p > 65535 {
		return "", fmt.Errorf("invalid port in -addr %q", addr)
	}
	if strings.EqualFold(host, "localhost") {
		ips, err := net.LookupHost(host)
		if err != nil {
			return "", fmt.Errorf("resolve localhost: %w", err)
		}
		for _, s := range ips {
			ip := net.ParseIP(s)
			if ip == nil || !ip.IsLoopback() {
				return "", fmt.Errorf("localhost resolves to non-loopback %s", s)
			}
		}
		return addr, nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "", fmt.Errorf("-addr host %q is not an IP address or localhost", host)
	}
	if !ip.IsLoopback() {
		return "", fmt.Errorf("-addr %q is not loopback; the UI refuses non-local access", addr)
	}
	return addr, nil
}

// run binds the UI to a loopback address, prints the token URL, and serves.
func (s *uiServer) run(addr string, openBrowser bool) error {
	norm, err := normalizeUIAddr(addr)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", norm)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		ln.Close()
		return fmt.Errorf("refusing to serve on non-loopback address %s", ln.Addr())
	}
	url := "http://" + ln.Addr().String() + "/?t=" + s.token
	fmt.Fprintln(os.Stderr, url)
	if openBrowser {
		go func() {
			if err := openInBrowser(url); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}()
	}
	return http.Serve(ln, s.handler())
}

// openInBrowser starts the platform opener and reaps the child. It only runs
// the binary LookPath found, and reports why nothing opened.
func openInBrowser(url string) error {
	for _, bin := range []string{"xdg-open", "open"} {
		path, err := exec.LookPath(bin)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, url)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("open browser: %w", err)
		}
		go func() { _ = cmd.Wait() }()
		return nil
	}
	return errors.New("no browser opener found (xdg-open or open)")
}

// runUI is the `portsh ui` subcommand.
func runUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:0", "loopback address to serve on")
	noOpen := fs.Bool("no-open", false, "do not open a browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := newUIServer(defaultStoreDir)
	if err != nil {
		return err
	}
	return s.run(*addr, !*noOpen)
}
