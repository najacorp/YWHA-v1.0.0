package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type technology struct {
	Key, Name, Ref string
	Bytes          int64
	Used           int
	Checked        string
}

var catalogList = []technology{
	{Key: "html", Name: "HTML / CSS / JS", Ref: image("caddy")},
	{Key: "php8.4", Name: "PHP 8.4", Ref: image("php8.4")},
	{Key: "php8.3", Name: "PHP 8.3", Ref: image("php8.3")},
	{Key: "php8.5", Name: "PHP 8.5", Ref: image("php8.5")},
	{Key: "composer", Name: "Composer", Ref: image("composer")},
	{Key: "node24", Name: "Next.js / Node 24", Ref: image("node24")},
	{Key: "node22", Name: "Next.js / Node 22", Ref: image("node22")},
	{Key: "rust", Name: "Rust", Ref: image("rust")},
	{Key: "debian", Name: "Rust / Debian", Ref: image("debian")},
	{Key: "compose", Name: "Docker Compose"},
}

func (t technology) Tag() string { v, _, _ := strings.Cut(t.Ref, "@"); return v }
func (t technology) Size() string {
	if t.Bytes == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f MiB", float64(t.Bytes)/(1<<20))
}
func (a *app) refreshCatalog(ctx context.Context) {
	e := engine()
	for _, t := range catalogList {
		if t.Ref == "" {
			continue
		}
		bytes := int64(0)
		timeout, cancel := context.WithTimeout(ctx, 2*time.Second)
		if raw, err := e.run(timeout, "image", "inspect", "--format", "{{.Size}}", t.Ref); err == nil {
			bytes, _ = strconv.ParseInt(raw, 10, 64)
		}
		cancel()
		_, _ = a.db.ExecContext(ctx, "INSERT INTO image_catalog VALUES(?,?,unixepoch()) ON CONFLICT(ref) DO UPDATE SET bytes=excluded.bytes, checked=excluded.checked", t.Ref, bytes)
	}
}
func (a *app) technologies(w http.ResponseWriter, r *http.Request, v view) {
	v.Page = "technologies"
	active, err := a.activeRoutes(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	for _, t := range catalogList {
		for _, d := range active {
			key := d.Profile
			if d.dynamic() {
				if cfg, err := d.runtimeConfig(); err == nil && cfg.Version != "" {
					key = cfg.Version
				}
			}
			if key == t.Key || (key == "rust" && t.Key == "debian") {
				t.Used++
			}
		}
		var stamp int64
		if a.db.QueryRowContext(r.Context(), "SELECT bytes,checked FROM image_catalog WHERE ref=?", t.Ref).Scan(&t.Bytes, &stamp) == nil {
			t.Checked = time.Unix(stamp, 0).UTC().Format("2006-01-02 15:04 UTC")
		}
		v.Catalog = append(v.Catalog, t)
	}
	render(w, v, 200)
}
