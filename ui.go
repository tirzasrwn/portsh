package main

import (
	"crypto/rand"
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

// rewriteContainer swaps the container id in the curl's URL path.
func rewriteContainer(curlText, id string) (string, error) {
	req, err := parseCurl(curlText)
	if err != nil {
		return "", err
	}
	loc := containerPath.FindStringIndex(req.url.Path)
	if loc == nil {
		return "", errors.New("curl has no container in its path")
	}
	newPath := req.url.Path[:loc[0]] + "/containers/" + id + req.url.Path[loc[1]:]
	if !strings.Contains(curlText, req.url.Path) {
		return "", errors.New("cannot locate the URL in the curl")
	}
	return strings.Replace(curlText, req.url.Path, newPath, 1), nil
}

type uiServer struct {
	dir   string
	token string
	tpl   *template.Template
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
		if t := r.URL.Query().Get("t"); t != "" && t == s.token {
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
		if c, err := r.Cookie("portsh_ui"); err == nil && c.Value == s.token {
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
	if !validServiceName(name) {
		http.Error(w, "invalid service name; use lowercase letters, digits, dot, dash, underscore", http.StatusBadRequest)
		return
	}
	if name != original {
		if _, err := readService(s.dir, name); err == nil {
			http.Error(w, fmt.Sprintf("%q already exists; delete it first or edit that service", name), http.StatusConflict)
			return
		}
	}
	text := r.PostFormValue("curl")
	if _, err := parseCurl(text); err != nil {
		http.Error(w, "invalid curl: "+err.Error(), http.StatusBadRequest)
		return
	}
	baseline := ""
	if original != "" {
		baseline, _ = readService(s.dir, original)
	}
	text, err := s.applyContainerField(baseline, text, strings.TrimSpace(r.PostFormValue("container")))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := writeService(s.dir, name, text); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/?t="+s.token, http.StatusSeeOther)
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
	if err := deleteService(s.dir, name); err != nil {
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
	st, ok := gitStoreStatus(s.dir)
	if !ok {
		http.Error(w, "not inside a git repository", http.StatusBadRequest)
		return
	}
	if err := appendGitignore(st.TopLevel, st.RelPath); err != nil {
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
	if _, err := strconv.Atoi(port); err != nil {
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
		go openInBrowser(url)
	}
	return http.Serve(ln, s.handler())
}

func openInBrowser(url string) {
	for _, bin := range []string{"xdg-open", "open"} {
		if _, err := exec.LookPath(bin); err == nil {
			exec.Command(bin, url).Start()
			return
		}
	}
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
