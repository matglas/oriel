// Package ui serves oriel's server-rendered interface and embedded assets.
//
// The UI is deliberately server-rendered: html/template for pages, one small
// stylesheet, vanilla JavaScript for progressive enhancement. There is no
// frontend build step and no framework.
package ui

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/matglas/oriel/internal/model"
	"github.com/matglas/oriel/internal/service"
)

//go:embed templates/*.html assets/*
var embedded embed.FS

// Server is the HTTP application.
type Server struct {
	svc     *service.Service
	tmpl    *template.Template
	mux     *http.ServeMux
	version string
	started time.Time
	md      goldmark.Markdown
}

// base is the data every page template receives through its own page struct.
type base struct {
	Title     string
	Active    string
	View      string
	Project   *model.Project
	Projects  []model.Project
	Tools     []toolLink
	BDVersion string
	Version   string
	Now       time.Time
}

type errorPage struct {
	base
	Code   int
	Detail string
	Hint   string
}

// shellView is the lightweight page frame rendered while project data loads
// in the background. The page content is filled in by app.js from AsyncSrc.
type shellView struct {
	base
	AsyncSrc string
}

// fragmentErrorView renders an error fragment that can replace a loading
// region without reloading the whole page.
type fragmentErrorView struct {
	Title    string
	Detail   string
	Hint     string
	RetryURL string
}

// panelLoadingView is the placeholder <aside> shown while an issue detail
// loads in the side panel or on the detail page.
type panelLoadingView struct {
	base
	IssueID  string
	AsyncSrc string
}

// New builds a Server and registers all routes.
func New(svc *service.Service, version string) (*Server, error) {
	s := &Server{
		svc:     svc,
		mux:     http.NewServeMux(),
		version: version,
		started: time.Now(),
		md: goldmark.New(
			goldmark.WithExtensions(extension.GFM),
		),
	}
	funcs := template.FuncMap{
		"statusLabel":   statusLabel,
		"statusClass":   statusClass,
		"priorityLabel": priorityLabel,
		"priorityClass": priorityClass,
		"typeLabel":     typeLabel,
		"ago":           ago,
		"fmtTime":       fmtTime,
		"shortDate":     shortDate,
		"pct":           pct,
		"add":           func(a, b int) int { return a + b },
		"sub":           func(a, b int) int { return a - b },
		"max": func(a, b int) int {
			if a > b {
				return a
			}
			return b
		},
		"truncate": truncate,
		"seq": func(n int) []int {
			out := make([]int, n)
			for i := range out {
				out[i] = i
			}
			return out
		},
		"join":       strings.Join,
		"markdown":   s.markdown,
		"prettyJSON": prettyJSON,
		"shortDateT": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Local().Format("Jan 2")
		},
		"fmtTimeT": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Local().Format("2006-01-02 15:04")
		},
		"lower":     strings.ToLower,
		"hasPrefix": strings.HasPrefix,
		"dict": func(values ...any) map[string]any {
			m := make(map[string]any, len(values)/2)
			for i := 0; i+1 < len(values); i += 2 {
				if k, ok := values[i].(string); ok {
					m[k] = values[i+1]
				}
			}
			return m
		},
	}
	tmpl, err := template.New("oriel").Funcs(funcs).ParseFS(embedded, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	s.tmpl = tmpl

	assets, err := fs.Sub(embedded, "assets")
	if err != nil {
		return nil, err
	}
	fileServer := http.StripPrefix("/assets/", http.FileServer(http.FS(assets)))
	s.mux.Handle("GET /assets/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	}))
	s.mux.HandleFunc("GET /favicon.svg", s.handleFavicon)
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/projects/{id}/revision", s.handleRevision)

	s.mux.HandleFunc("GET /{$}", s.handleHome)
	s.mux.HandleFunc("POST /projects/add", s.handleProjectAdd)
	s.mux.HandleFunc("POST /projects/remove", s.handleProjectRemove)
	s.mux.HandleFunc("POST /projects/pin", s.handleProjectPin)

	s.mux.HandleFunc("GET /p/{id}", s.handleOverview)
	s.mux.HandleFunc("POST /p/{id}/refresh", s.handleRefresh)
	s.mux.HandleFunc("GET /p/{id}/issues", s.handleIssues)
	s.mux.HandleFunc("GET /p/{id}/issues/{issue}", s.handleIssue)
	s.mux.HandleFunc("GET /p/{id}/graph", s.handleGraph)
	s.mux.HandleFunc("GET /p/{id}/board", s.handleBoard)
	s.mux.HandleFunc("GET /p/{id}/epics", s.handleEpics)
	s.mux.HandleFunc("GET /p/{id}/health", s.handleHealth)
	s.mux.HandleFunc("GET /p/{id}/memories", s.handleMemories)
	return s, nil
}

// Handler returns the HTTP handler with security headers and POST origin
// checks applied.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				s.renderError(w, r, http.StatusInternalServerError, "Something went wrong", "oriel hit an unexpected error while rendering this page.")
			}
		}()
		// Inline style attributes are allowed only for data-driven bar widths;
		// scripts remain strictly same-origin with no inline script.
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		// Reject DNS-rebinding requests: Host must be loopback or one of the
		// addresses oriel was configured to serve (ORIEL_ALLOWED_HOSTS).
		if !hostAllowed(r.Host) {
			http.Error(w, "unrecognized Host header", http.StatusMisdirectedRequest)
			return
		}
		if r.Method == http.MethodPost && !sameOrigin(r) {
			log.Printf("refused POST %s: origin=%q host=%q fetch-site=%q", r.URL.Path,
				r.Header.Get("Origin"), r.Host, r.Header.Get("Sec-Fetch-Site"))
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "localhost" || host == "" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	allowed := os.Getenv("ORIEL_ALLOWED_HOSTS")
	if strings.TrimSpace(allowed) == "*" {
		return true
	}
	for _, a := range strings.Split(allowed, ",") {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && (a == host || a == strings.ToLower(hostport)) {
			return true
		}
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	// Fetch Metadata is sent by modern browsers and cannot be forged by a
	// cross-site page; reject cross-site POSTs even before checking Origin.
	fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if fetchSite == "cross-site" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true // non-browser or same-origin form; browsers send Origin on POST
	}
	if strings.EqualFold(origin, "null") {
		// The OpenCode side-panel browser (and some privacy modes) submits
		// forms from an opaque origin, so the Origin header is literally
		// "null". The Host allowlist above still prevents DNS rebinding, and
		// cross-site Fetch Metadata is rejected at the top of this function.
		return fetchSite != "cross-site"
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	// The page may be addressed through a different local name (the public
	// ORIEL_URL) while a proxy or browser preserves another Host header.
	if pub := os.Getenv("ORIEL_URL"); pub != "" {
		if pu, err := url.Parse(pub); err == nil && strings.EqualFold(u.Host, pu.Host) {
			return true
		}
	}
	// Fetch Metadata saying same-origin/none is authoritative for browsers.
	if fetchSite == "same-origin" || fetchSite == "none" {
		return true
	}
	// The page may have been opened under another local name of this same
	// oriel instance (localhost, loopback, a ZeroTier address or one of the
	// configured listen hosts) and posted back to a different one.
	if originOnAllowedHost(u) {
		return true
	}
	return false
}

func originOnAllowedHost(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	allowed := strings.ToLower(os.Getenv("ORIEL_ALLOWED_HOSTS"))
	if strings.TrimSpace(allowed) == "*" {
		// Wildcard binds accept only loopback/private-network origins.
		ip := net.ParseIP(host)
		return (ip != nil && (ip.IsLoopback() || ip.IsPrivate())) || host == "localhost"
	}
	for _, a := range strings.Split(allowed, ",") {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && (a == host || a == strings.ToLower(u.Host)) {
			return true
		}
	}
	return false
}

func (s *Server) base(r *http.Request, title, active, view string) base {
	b := base{
		Title:     title,
		Active:    active,
		View:      view,
		Projects:  s.svc.Projects(),
		Tools:     loadTools(""),
		BDVersion: s.svc.Version(r.Context()),
		Version:   s.version,
		Now:       time.Now(),
	}
	if id := r.PathValue("id"); id != "" {
		if p, ok := s.svc.Project(id); ok {
			b.Project = &p
		}
	}
	return b
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func isFragmentRequest(r *http.Request) bool {
	return r.URL.Query().Get("fragment") == "1"
}

// fragmentURL returns the current path with fragment=1 and the existing query
// (filters, panel, tab, ...) preserved.
func fragmentURL(r *http.Request) string {
	q := r.URL.Query()
	q.Set("fragment", "1")
	return r.URL.Path + "?" + q.Encode()
}

func (s *Server) renderPending(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) renderFragmentError(w http.ResponseWriter, r *http.Request, title, detail, hint string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	v := fragmentErrorView{Title: title, Detail: detail, Hint: hint, RetryURL: r.URL.RequestURI()}
	if err := s.tmpl.ExecuteTemplate(w, "fragment_error", v); err != nil {
		log.Printf("template fragment_error: %v", err)
	}
}

func (s *Server) renderShell(w http.ResponseWriter, r *http.Request, active, view, title string) {
	v := shellView{
		base:     s.base(r, title, active, view),
		AsyncSrc: fragmentURL(r),
	}
	s.render(w, r, http.StatusOK, "shell_page", v)
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, title, detail string) {
	data := errorPage{Code: status, Detail: detail}
	if r != nil {
		data.base = s.base(r, title, "", "")
	} else {
		data.base = base{Title: title, Tools: loadTools(""), Version: s.version, Now: time.Now()}
	}
	data.Title = title
	s.render(w, r, status, "error.html", data)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusNotFound, "Not found", "That page or project does not exist. It may have been removed from the registry.")
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	data, err := embedded.ReadFile("assets/favicon.svg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write(data)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"ok":true,"name":"oriel","version":%q,"projects":%d}`+"\n", s.version, len(s.svc.Projects()))
}

func (s *Server) handleRevision(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if _, ok := s.svc.Project(id); !ok {
		http.NotFound(w, r)
		return
	}
	// SnapshotCached never waits on bd; it returns the cached copy and
	// schedules a background refresh when cold or stale.
	snap, _, loading := s.svc.SnapshotCached(id)
	if snap == nil {
		fmt.Fprintf(w, `{"revision":"","age_ms":0,"loading":%t}`, loading)
		return
	}
	age := time.Since(snap.FetchedAt).Milliseconds()
	if age < 0 {
		age = 0
	}
	rev, _ := json.Marshal(snap.Revision)
	fmt.Fprintf(w, `{"revision":%s,"age_ms":%d}`, rev, age)
}

func (s *Server) markdown(input string) template.HTML {
	if strings.TrimSpace(input) == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := s.md.Convert([]byte(input), &buf); err != nil {
		return template.HTML("<p>" + html.EscapeString(input) + "</p>")
	}
	// goldmark runs with raw HTML disabled (its default), so agent-authored
	// issue text cannot inject markup or scripts.
	return template.HTML(buf.String())
}

// ---- presentation helpers used by templates ----

func statusLabel(s string) string {
	switch s {
	case "in_progress":
		return "in progress"
	case "":
		return "unknown"
	default:
		return strings.ReplaceAll(s, "_", " ")
	}
}

func statusClass(s string) string {
	switch s {
	case "open":
		return "b-open"
	case "in_progress":
		return "b-in_progress"
	case "blocked":
		return "b-blocked"
	case "deferred":
		return "b-deferred"
	case "closed":
		return "b-closed"
	case "pinned":
		return "b-pinned"
	case "hooked":
		return "b-hooked"
	default:
		return "b-neutral"
	}
}

func priorityLabel(p int) string {
	if p < 0 || p > 4 {
		return fmt.Sprintf("P%d", p)
	}
	return fmt.Sprintf("P%d", p)
}

func priorityClass(p int) string {
	switch {
	case p <= 0:
		return "p0"
	case p == 1:
		return "p1"
	case p == 2:
		return "p2"
	case p == 3:
		return "p3"
	default:
		return "p4"
	}
}

func typeLabel(t string) string {
	if t == "" {
		return "issue"
	}
	return t
}

func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func ago(v any) string {
	var t time.Time
	var ok bool
	switch x := v.(type) {
	case time.Time:
		t, ok = x, !x.IsZero()
	case string:
		t, ok = parseTime(x)
	}
	if !ok {
		return "—"
	}
	d := time.Since(t)
	if d < 0 {
		d = -d
		return "in " + humanDuration(d)
	}
	if d < time.Minute {
		return "just now"
	}
	return humanDuration(d) + " ago"
}

func humanDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dmo", int(d.Hours()/(24*30)))
	}
}

func fmtTime(s string) string {
	t, ok := parseTime(s)
	if !ok {
		return "—"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func shortDate(s string) string {
	t, ok := parseTime(s)
	if !ok {
		return "—"
	}
	return t.Local().Format("Jan 2")
}

func pct(part, total int) int {
	if total <= 0 {
		return 0
	}
	return int(float64(part)*100/float64(total) + 0.5)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func prettyJSON(v any) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	s := string(data)
	if len(s) > 4000 {
		s = s[:4000] + "\n…"
	}
	return s
}
