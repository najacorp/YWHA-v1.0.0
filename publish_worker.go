package main

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed Caddyfile
var baseline string

type deployment struct {
	ID, Project, Source, Root, Host, Artifact, Operation, Profile, Runtime string
	SPA                                                                    bool
}
type caddyClient struct {
	admin    *http.Client
	probe    *http.Client
	probeURL string
}

func newCaddy() *caddyClient {
	return &caddyClient{
		admin: &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{}
			return d.DialContext(ctx, "unix", env("YWHA_CADDY_SOCKET", "/control/caddy.sock"))
		}}},
		probe:    &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		probeURL: env("YWHA_PROBE_URL", "http://proxy:9080"),
	}
}
func (c *caddyClient) load(ctx context.Context, conf string) error {
	req, err := http.NewRequestWithContext(ctx, "POST", "http://caddy/load", strings.NewReader(conf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/caddyfile")
	res, err := c.admin.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("caddy configuration: %s (%s)", res.Status, strings.TrimSpace(string(detail)))
	}
	return nil
}
func (c *caddyClient) checkPath(ctx context.Context, host, id, path string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.probeURL+path, nil)
	if err != nil {
		return err
	}
	req.Host = host
	res, err := c.probe.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 400 || res.Header.Get("X-YWHA-Version") != id {
		return fmt.Errorf("route check returned %s, expected version %s", res.Status, id)
	}
	return nil
}
func appendRoute(conf *bytes.Buffer, d deployment) error {
	if !d.dynamic() {
		return appendStatic(conf, d, d.ID)
	}
	if !idPattern.MatchString(d.ID) {
		return errors.New("invalid deployment id")
	}
	backend, err := d.backend()
	if err != nil {
		return err
	}
	fmt.Fprintf(conf, " header >X-YWHA-Version %s\n reverse_proxy %s\n", d.ID, backend)
	return nil
}
func appendStatic(conf *bytes.Buffer, d deployment, header string) error {
	if !idPattern.MatchString(d.ID) || !idPattern.MatchString(d.Artifact) {
		return errors.New("invalid deployment id")
	}
	fmt.Fprintf(conf, ` root * /sites/%s
 header {
  X-YWHA-Version %s
  X-Content-Type-Options nosniff
  Referrer-Policy strict-origin-when-cross-origin
  Cache-Control no-cache
 }
 @assets path_regexp assets (?i)\.(css|js|mjs|png|jpg|jpeg|webp|svg|avif|ico|woff2?|ttf)$
 header @assets >Cache-Control "public, max-age=3600"
 @hidden path_regexp hidden (^|/)\.
 encode zstd gzip
 route {
  respond @hidden 404
`, d.Artifact, header)
	if d.SPA {
		fmt.Fprintln(conf, ` @clean not path_regexp \.[^/]*$
  try_files @clean {path} {path}/ /index.html`)
	}
	fmt.Fprintln(conf, ` file_server
 }
 handle_errors 404 {
  @custom file /404.html
  rewrite @custom /404.html
  file_server @custom {
   status 404
  }
  respond 404
 }`)
	return nil
}
func caddyRoutes(live []deployment, candidate *deployment) (string, error) {
	var b bytes.Buffer
	b.WriteString(baseline)
	routes := append([]deployment(nil), live...)
	if candidate != nil {
		routes = append(routes, *candidate)
	}
	for _, d := range routes {
		host, err := domain(d.Host)
		if err != nil || host != d.Host {
			return "", errors.New("invalid persisted hostname")
		}
		if candidate != nil && candidate.ID == d.ID {
			fmt.Fprintf(&b, "\nhttp://candidate-%s.test:9080 {\n", d.ID)
			if err := appendRoute(&b, d); err != nil {
				return "", err
			}
			b.WriteString("}\n")
			continue
		}
		fmt.Fprintf(&b, "\nhttps://%s {\n", host)
		if env("YWHA_INTERNAL_TLS", "0") == "1" {
			b.WriteString(" tls internal\n")
		}
		if err := appendRoute(&b, d); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "}\n\nhttp://%s:9080 {\n", host)
		if err := appendRoute(&b, d); err != nil {
			return "", err
		}
		b.WriteString("}\n")
	}
	return b.String(), nil
}
func (a *app) proxyConfig(ctx context.Context, routes []deployment, candidate *deployment) (string, error) {
	cfg, err := caddyRoutes(routes, candidate)
	if err != nil {
		return "", err
	}
	panel := a.getSetting(ctx, "panel_host")
	if panel != "" {
		host, err := domain(panel)
		if err != nil || host != panel {
			return "", errors.New("invalid panel host")
		}
		cert := ""
		if env("YWHA_INTERNAL_TLS", "0") == "1" {
			cert = " tls internal\n"
		}
		cfg += fmt.Sprintf("\nhttps://%s {\n%s reverse_proxy ywha-control-web:8080\n}\n", host, cert)
	}
	return cfg, nil
}
func (a *app) activeRoutes(ctx context.Context) ([]deployment, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT d.id,d.project,d.source,d.public_root,p.hostname,d.spa,d.artifact_id,d.profile,d.runtime FROM projects p JOIN deployments d ON d.id=p.active ORDER BY p.hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var routes []deployment
	for rows.Next() {
		var d deployment
		if err = rows.Scan(&d.ID, &d.Project, &d.Source, &d.Root, &d.Host, &d.SPA, &d.Artifact, &d.Profile, &d.Runtime); err != nil {
			return nil, err
		}
		routes = append(routes, d)
	}
	return routes, rows.Err()
}
func updateState(ctx context.Context, tx *sql.Tx, id, state, diag string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE deployments SET state=?, diagnostic=?, lease_until=CASE WHEN ? IN ('preparing','health_check','switching') THEN lease_until END WHERE id=?", state, diag, state, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO events(deployment,state) VALUES(?,?)", id, state)
	return err
}
func (a *app) state(ctx context.Context, id, state, diag string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = updateState(ctx, tx, id, state, diag); err != nil {
		return err
	}
	return tx.Commit()
}
func (a *app) artifact(ctx context.Context, d deployment) error {
	if !idPattern.MatchString(d.ID) || !idPattern.MatchString(d.Source) || !idPattern.MatchString(d.Artifact) {
		return errors.New("invalid stage id")
	}
	if d.Root != "." {
		normalized, err := normalize(d.Root)
		if err != nil || normalized != d.Root || ignored(d.Root) {
			return errors.New("invalid public root")
		}
	}
	dest := env("YWHA_SITES", filepath.Join(a.data, "sites"))
	artifact := filepath.Join(dest, d.Artifact)
	if ready, err := os.OpenRoot(artifact); err == nil {
		defer ready.Close()
		if entry, err := ready.Lstat("index.html"); err == nil && isOrdinary(entry) {
			return nil
		}
		return errors.New("diag.publish.artifact_invalid")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if d.Operation == "rollback" {
		return errors.New("diag.publish.artifact_missing")
	}
	staged, err := os.OpenRoot(filepath.Join(a.data, "staging", d.Source))
	if err != nil {
		return err
	}
	defer staged.Close()
	source, err := staged.OpenRoot(d.Root)
	if err != nil {
		return err
	}
	defer source.Close()
	if err = os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dest, ".work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	target, err := os.OpenRoot(work)
	if err != nil {
		return err
	}
	defer target.Close()
	report, err := takeFolder(ctx, source, target)
	if err != nil {
		return err
	}
	ok := false
	for _, r := range report.Roots {
		if r == "." {
			ok = true
			break
		}
	}
	if !ok {
		return errors.New("diag.intake.index")
	}
	return os.Rename(work, artifact)
}
func (a *app) publish(ctx context.Context, c *caddyClient, d deployment) (err error) {
	diag := "diag.publish.artifact"
	defer func() {
		if errors.Is(err, errJobCanceled) {
			_ = a.state(ctx, d.ID, "canceled", "")
		} else if err != nil && ctx.Err() == nil {
			if stateErr := a.state(ctx, d.ID, "failed", diag); stateErr != nil {
				slog.Error("record error", "error", stateErr)
			}
		}
	}()
	cfg, err := d.runtimeConfig()
	if err != nil {
		return err
	}
	if cfg.Health == "" {
		cfg.Health = "/"
	}
	if d.dynamic() {
		e := engine()
		if err = a.runtimeArtifact(ctx, e, d); err != nil {
			if c := strings.SplitN(err.Error(), ":", 2)[0]; strings.HasPrefix(c, "diag.") {
				diag = c
			}
			return err
		}
		diag = "diag.runtime.start"

		if err = a.startRuntime(ctx, e, d); err != nil {
			return err
		}
	} else if err = a.artifact(ctx, d); err != nil {
		return err
	}
	a.routeMu.Lock()
	defer a.routeMu.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	routes, err := a.activeRoutes(ctx)
	if err != nil {
		return err
	}
	prev, err := a.proxyConfig(ctx, routes, nil)
	if err != nil {
		return err
	}
	trial, err := a.proxyConfig(ctx, routes, &d)
	if err != nil {
		return err
	}
	diag = "diag.publish.health"
	if err = a.state(ctx, d.ID, "health_check", ""); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			retry, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if restoreErr := c.load(retry, prev); restoreErr != nil {
				slog.Error("restore Caddy configuration", "error", restoreErr)
			}
		}
	}()
	if err = c.load(ctx, trial); err != nil {
		return err
	}
	candidate := "candidate-" + d.ID + ".test"
	if d.dynamic() {
		health, stop := context.WithTimeout(ctx, 60*time.Second)
		defer stop()
		successes := 0
		for successes < 3 {
			if e := c.checkPath(health, candidate, d.ID, cfg.Health); e == nil {
				successes++
			} else {
				successes = 0
			}
			if successes == 3 {
				break
			}
			select {
			case <-health.Done():
				return errors.New("diag.runtime.health")
			case <-time.After(2 * time.Second):
			}
		}
	} else if err = c.checkPath(ctx, candidate, d.ID, cfg.Health); err != nil {
		return err
	}
	updated := make([]deployment, 0, len(routes)+1)
	for _, live := range routes {
		if live.Project != d.Project {
			updated = append(updated, live)
		}
	}
	updated = append(updated, d)
	next, err := a.proxyConfig(ctx, updated, nil)
	if err != nil {
		return err
	}
	diag = "diag.publish.switch"
	if err = a.state(ctx, d.ID, "switching", ""); err != nil {
		return err
	}
	if err = c.load(ctx, next); err != nil {
		return err
	}
	if err = c.checkPath(ctx, d.Host, d.ID, cfg.Health); err != nil {
		return err
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var requested bool
	if err = tx.QueryRowContext(ctx, "SELECT cancel_requested FROM deployments WHERE id=?", d.ID).Scan(&requested); err != nil {
		return err
	}
	if requested {
		return errJobCanceled
	}
	for _, prior := range routes {
		if prior.Project == d.Project {
			if err = updateState(ctx, tx, prior.ID, "superseded", ""); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE projects SET active=? WHERE id=?", d.ID, d.Project); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO domain_checks(project) VALUES(?) ON CONFLICT(project) DO UPDATE SET requested=1`, d.Project); err != nil {
		return err
	}
	if err = updateState(ctx, tx, d.ID, "live", ""); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	for _, prior := range routes {
		if prior.Project == d.Project && prior.Artifact != d.Artifact && prior.dynamic() {
			go func() {
				time.Sleep(30 * time.Second)
				var stillUsed bool
				qerr := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM deployments d JOIN projects p ON p.id=d.project WHERE d.artifact_id=? AND (p.active=d.id OR d.state IN ('queued','preparing','health_check','switching','interrupted')))", prior.Artifact).Scan(&stillUsed)
				if qerr == nil && !stillUsed {
					a.stopRuntime(prior, false)
				}
			}()
		}
	}
	return nil
}

var errJobCanceled = errors.New("diag.job.canceled")

func (a *app) worker(ctx context.Context) error {
	guard, err := a.lockWorker()
	if err != nil {
		return err
	}
	defer guard.Close()
	c := newCaddy()
	var last, catalogAt, maintenanceAt time.Time
	finished := make(chan bool, 2)
	busyHTML, busyRuntime := false, false
	var lastPanel string
	go func() {
		for ctx.Err() == nil {
			a.checkDomains(ctx)
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		for ctx.Err() == nil {
			a.collectStats(ctx)
			select {
			case <-time.After(30 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}()

	first := true
	for {
		if ctx.Err() != nil {
			for busyHTML || busyRuntime {
				if <-finished {
					busyRuntime = false
				} else {
					busyHTML = false
				}
			}
			return nil
		}
		if !busyHTML && !busyRuntime && time.Since(last) >= 5*time.Second {
			last = time.Now()
			routes, err := a.activeRoutes(ctx)
			if err != nil {
				return err
			}
			panel := a.getSetting(ctx, "panel_host")
			restore := first || panel != lastPanel
			for _, d := range routes {
				cfg, _ := d.runtimeConfig()
				if cfg.Health == "" {
					cfg.Health = "/"
				}
				if err = c.checkPath(ctx, d.Host, d.ID, cfg.Health); err != nil {
					if d.dynamic() {
						if startErr := a.startRuntime(ctx, engine(), d); startErr != nil {
							slog.Warn("reconcile container", "error", startErr)
						}
					}
					restore = true
				}
			}
			if restore {
				conf, err := a.proxyConfig(ctx, routes, nil)
				if err != nil {
					return err
				}
				if err = c.load(ctx, conf); err == nil {
					first = false
					lastPanel = panel
				} else {
					slog.Warn("Caddy not ready", "error", err)
					first = true
				}
			}
		}
		if !first && time.Since(catalogAt) >= time.Minute {
			catalogAt = time.Now()
			a.refreshCatalog(ctx)
		}
		if !first && !busyHTML && !busyRuntime && time.Since(maintenanceAt) > time.Hour {
			maintenanceAt = time.Now()
			a.housekeep(ctx)
		}
		if !first {
			d, err := a.claimJob(ctx, !busyHTML, !busyRuntime, !busyHTML && !busyRuntime)
			if err == nil {
				dynamic := d.dynamic()
				if dynamic {
					busyRuntime = true
				} else {
					busyHTML = true
				}
				go func() { defer func() { finished <- dynamic }(); a.runJob(ctx, c, d) }()
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
				return err
			}
		}
		select {
		case dynamic := <-finished:
			if dynamic {
				busyRuntime = false
			} else {
				busyHTML = false
			}
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}
