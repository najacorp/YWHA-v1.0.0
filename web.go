package main

import (
	"bytes"
	"database/sql"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

type view struct {
	Page, Language, User, Error, SourceName, Diagnostic string
	Folders, Diagnostics, Events                        []string
	Stage                                               stageView
	Project                                             named
	Projects                                            []named
	Target                                              named
	History                                             []named
	Catalog                                             []technology
	ActionKey                                           string
	Metrics                                             metrics
	Usage                                               []usage
	Domains                                             []domainView
	Expected4, Expected6, PanelHost, Version, Return    string
}

func (v view) State(state string) string {
	switch state {
	case "queued":
		return v.Msg("queued")
	case "preparing":
		return v.Msg("preparing_files")
	case "health_check":
		return v.Msg("checking_version")
	case "switching":
		return v.Msg("switching_route")
	case "live":
		return v.Msg("route_verified_at_the_proxy")
	case "interrupted":
		return v.Msg("interrupted_waiting_to_resume")
	case "canceled":
		return v.Msg("canceled")
	case "superseded":
		return v.Msg("previous_version")
	case "failed":
		return v.Msg("failed")
	default:
		return state
	}
}

func (v view) T(pt, en string) string {
	if v.Language == "en" {
		return en
	}
	return pt
}

var pages = template.Must(template.ParseFS(assets, "ui/*.html"))

func render(w http.ResponseWriter, v view, status int) {
	var b bytes.Buffer
	if err := pages.ExecuteTemplate(&b, "layout", v); err != nil {
		slog.Error("render", "error", err)
		http.Error(w, "Internal server error", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}
func browserLanguage(r *http.Request) string {
	return negotiateLanguage(r.Header.Get("Accept-Language"))
}
func setSession(w http.ResponseWriter, t string, max int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: t, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: max})
}
func (a *app) owned(r *http.Request) (bool, error) {
	var n int
	err := a.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM owner)").Scan(&n)
	return n == 1, err
}
func serverError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	http.Error(w, "Internal server error", 500)
}
func (a *app) require(next func(http.ResponseWriter, *http.Request, view)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || len(c.Value) != 64 {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		v := view{Return: r.URL.RequestURI()}
		err = a.db.QueryRowContext(r.Context(), "SELECT username,language FROM owner WHERE id=1 AND EXISTS(SELECT 1 FROM sessions WHERE digest=? AND expires>unixepoch())", hash(c.Value)).Scan(&v.User, &v.Language)
		if errors.Is(err, sql.ErrNoRows) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		next(w, r, v)
	}
}
func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := a.db.PingContext(r.Context()); err != nil {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("ok\n"))
	})
	assetsMap := map[string]struct{ path, kind string }{
		"style.css":       {"ui/style.css", "text/css; charset=utf-8"},
		"icons.svg":       {"ui/vendor/icons.svg", "image/svg+xml"},
		"htmx.min.js":     {"ui/vendor/htmx.min.js", "text/javascript; charset=utf-8"},
		"sse.js":          {"ui/vendor/sse.js", "text/javascript; charset=utf-8"},
		"plex-sans.woff2": {"ui/fonts/plex-sans.woff2", "font/woff2"},
		"plex-mono.woff2": {"ui/fonts/plex-mono.woff2", "font/woff2"},
		"options.js":      {"ui/options.js", "text/javascript; charset=utf-8"},
		"upload.js":       {"ui/upload.js", "text/javascript; charset=utf-8"},
		"deployment.js":   {"ui/deployment.js", "text/javascript; charset=utf-8"},
		"language.js":     {"ui/language.js", "text/javascript; charset=utf-8"},
	}
	mux.HandleFunc("GET /assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		asset, ok := assetsMap[r.PathValue("file")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, err := assets.ReadFile(asset.path)
		if err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Content-Type", asset.kind)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /{$}", a.require(func(w http.ResponseWriter, r *http.Request, v view) {
		v.Page = "overview"
		a.metricsMu.Lock()
		v.Metrics = a.metrics
		a.metricsMu.Unlock()
		v.Usage = a.engineStats(r.Context())
		var err error
		v.Projects, err = a.loadProjects(r)
		if err != nil {
			serverError(w, err)
			return
		}
		render(w, v, 200)
	}))
	mux.HandleFunc("GET /domains", a.require(a.domainPage))
	mux.HandleFunc("POST /domains/{project}/check", a.require(a.recheckDomain))
	mux.HandleFunc("POST /language", a.require(a.setLanguage))
	mux.HandleFunc("GET /settings", a.require(a.settingsPage))
	mux.HandleFunc("POST /settings", a.require(a.settingsPage))
	mux.HandleFunc("GET /technologies", a.require(a.technologies))
	mux.HandleFunc("GET /publish", a.require(a.publishPage))
	mux.HandleFunc("POST /intake/{kind}", a.require(a.intakePage))
	mux.HandleFunc("GET /publish/{source}", a.require(a.showReview))
	mux.HandleFunc("POST /publish/{source}", a.require(a.confirm))
	mux.HandleFunc("GET /deployments/{id}", a.require(a.deploymentsPage))
	mux.HandleFunc("GET /deployments/{id}/events", a.require(a.eventStream))
	mux.HandleFunc("GET /deployments/{id}/log", a.require(a.jobLog))
	mux.HandleFunc("POST /deployments/{id}/{action}", a.require(a.jobAction))
	mux.HandleFunc("/claim", a.authPage(true))
	mux.HandleFunc("/login", a.authPage(false))
	mux.HandleFunc("POST /logout", a.require(func(w http.ResponseWriter, r *http.Request, v view) {
		c, _ := r.Cookie(cookieName)
		if _, err := a.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE digest=?", hash(c.Value)); err != nil {
			serverError(w, err)
			return
		}
		setSession(w, "", -1)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}))
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; font-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("HX-Request") == "true" && r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-YWHA") != "1" {
			http.Error(w, "Missing request header", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func (a *app) authPage(claim bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owned, err := a.owned(r)
		if err != nil {
			serverError(w, err)
			return
		}
		if claim && owned {
			http.NotFound(w, r)
			return
		}
		if !claim && !owned {
			http.Redirect(w, r, "/claim", http.StatusSeeOther)
			return
		}
		v := view{Page: "login", Language: browserLanguage(r)}
		if claim {
			v.Page = "claim"
		}
		if r.Method == "GET" {
			render(w, v, 200)
			return
		}
		if r.Method != "POST" {
			w.Header().Set("Allow", "GET, POST")
			w.WriteHeader(405)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", 400)
			return
		}
		if r.PostForm.Get("language") == "en" || r.PostForm.Get("language") == "pt-BR" {
			v.Language = r.PostForm.Get("language")
		}
		// Shared rate limit: the deployment supports one owner, so no client IP is trusted.
		select {
		case a.attempts <- struct{}{}:
			time.AfterFunc(time.Second, func() { <-a.attempts })
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Try again in a moment", http.StatusTooManyRequests)
			return
		}
		select {
		case a.loginSlots <- struct{}{}:
			defer func() { <-a.loginSlots }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Try again in a moment", http.StatusTooManyRequests)
			return
		}
		name, pw := strings.TrimSpace(r.PostForm.Get("username")), r.PostForm.Get("password")
		var t string
		if claim {
			t, err = a.claim(r.Context(), strings.TrimSpace(r.PostForm.Get("token")), name, pw, v.Language)
		} else {
			t, err = a.login(r.Context(), name, pw)
		}
		switch {
		case err == nil:
			setSession(w, t, 43200)
			http.Redirect(w, r, "/", http.StatusSeeOther)
		case errors.Is(err, errUnavailable):
			http.NotFound(w, r)
		case errors.Is(err, errCredentials):
			v.Error = v.Msg("check_the_details_and_try_again")
			render(w, v, 401)
		default:
			serverError(w, err)
		}
	}
}
