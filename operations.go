package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type metrics struct {
	CPU                                                 float64
	CPUOK                                               bool
	RAM, TotalRAM, Disk, TotalDisk, AvailableDisk, Swap uint64
	Stamp                                               string
}
type usage struct{ Name, CPU, Memory, Stamp string }

func (m metrics) CPUText() string { return fmt.Sprintf("%.1f%%", m.CPU) }
func sizeIEC(n uint64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.0f MiB", float64(n)/(1<<20))
}
func (m metrics) MemoryText() string { return sizeIEC(m.RAM) + " / " + sizeIEC(m.TotalRAM) }
func (m metrics) DiskText() string   { return sizeIEC(m.Disk) + " / " + sizeIEC(m.TotalDisk) }
func (m metrics) DiskFree() string   { return sizeIEC(m.AvailableDisk) }
func cpuTicks() (sum, idle uint64) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	if !scan.Scan() {
		return
	}
	fields := strings.Fields(scan.Text())
	if len(fields) < 9 || fields[0] != "cpu" {
		return
	}
	for i, s := range fields[1:9] {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, 0
		}
		sum += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return
}
func memStatus() (total, available, swap uint64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			available = n * 1024
		case "SwapTotal:":
			swap = n * 1024
		}
	}
	return
}
func (a *app) measuring(ctx context.Context) {
	lastSum, lastIdle := cpuTicks()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		n, idle := cpuTicks()
		m := metrics{Stamp: time.Now().UTC().Format("2006-01-02 15:04:05 UTC")}
		if n > lastSum && idle >= lastIdle && idle-lastIdle <= n-lastSum {
			m.CPUOK = true
			m.CPU = 100 * (1 - float64(idle-lastIdle)/float64(n-lastSum))
		}
		lastSum, lastIdle = n, idle
		total, available, swap := memStatus()
		if total >= available {
			m.TotalRAM, m.RAM, m.Swap = total, total-available, swap
		}
		var fs syscall.Statfs_t
		if syscall.Statfs(a.data, &fs) == nil && fs.Blocks >= fs.Bfree {
			b := uint64(fs.Bsize)
			m.Disk, m.TotalDisk, m.AvailableDisk = (fs.Blocks-fs.Bfree)*b, fs.Blocks*b, fs.Bavail*b
		}
		a.metricsMu.Lock()
		a.metrics = m
		a.metricsMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (a *app) engineStats(ctx context.Context) []usage {
	rows, err := a.db.QueryContext(ctx, "SELECT container,cpu,memory,stamp FROM engine_stats ORDER BY container")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []usage
	for rows.Next() {
		var u usage
		var ts int64
		if err := rows.Scan(&u.Name, &u.CPU, &u.Memory, &ts); err != nil {
			continue
		}
		u.Stamp = time.Unix(ts, 0).UTC().Format("2006-01-02 15:04 UTC")
		out = append(out, u)
	}
	return out
}
func (a *app) collectStats(ctx context.Context) {
	e := engine()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	prefix := env("YWHA_INSTALLATION", "ywha")
	args := []string{"stats", "--no-stream", "--format", "{{json .}}", prefix + "-web-1", prefix + "-worker-1", prefix + "-proxy-1"}
	if list, err := e.run(ctx, "ps", "--filter", "label=ywha.managed=true", "--filter", "label=ywha.installation="+prefix, "--format", "{{.Names}}"); err == nil {
		for _, name := range strings.Fields(list) {
			if strings.HasPrefix(name, "ywha-") {
				args = append(args, name)
			}
		}
	}
	raw, err := e.run(ctx, args...)
	if err != nil {
		return
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM engine_stats"); err != nil {
		return
	}
	for _, line := range strings.Split(raw, "\n") {
		var d struct{ Name, CPUPerc, MemUsage string }
		if json.Unmarshal([]byte(line), &d) != nil || d.Name == "" || strings.HasSuffix(d.MemUsage, "/ 0B") {
			continue
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO engine_stats VALUES(?,?,?,unixepoch())", d.Name, d.CPUPerc, d.MemUsage); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

type domainObservation struct {
	Expected4, Expected6                           string
	A, AAAA                                        []string
	DNS, Route, TLS, SeenVersion, Expires, Updated string
}
type domainView struct {
	Project, Name, Host, ExpectedVersion string
	Observation                          domainObservation
}

func safePublic(ip netip.Addr) bool {
	return ip.IsValid() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}
func (a *app) getSetting(ctx context.Context, key string) string {
	var val string
	_ = a.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name=?", key).Scan(&val)
	return val
}
func (a *app) inspectDomain(parent context.Context, p domainView) domainObservation {
	ob := domainObservation{Expected4: a.getSetting(parent, "expected_ipv4"), Expected6: a.getSetting(parent, "expected_ipv6"), DNS: "pending", Route: "pending", TLS: "pending", Updated: time.Now().UTC().Format(time.RFC3339)}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", p.Host)
	if err != nil {
		ob.DNS = "unresolved"
		return ob
	}
	good, selected := true, netip.Addr{}
	seen4, seen6 := false, false
	for _, ip := range ips {
		ip = ip.Unmap()
		s := ip.String()
		if ip.Is4() {
			ob.A = append(ob.A, s)
			seen4 = true
			good = good && s == ob.Expected4
		} else {
			ob.AAAA = append(ob.AAAA, s)
			seen6 = true
			good = good && s == ob.Expected6
		}
		if safePublic(ip) && (s == ob.Expected4 || s == ob.Expected6) {
			selected = ip
		}
	}
	if !good || seen4 != (ob.Expected4 != "") || seen6 != (ob.Expected6 != "") || !selected.IsValid() {
		ob.DNS = "mismatch"
		return ob
	}
	ob.DNS = "verified"
	if p.ExpectedVersion == "" {
		return ob
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		dialer := net.Dialer{}
		return dialer.DialContext(ctx, network, net.JoinHostPort(selected.String(), "443"))
	}, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+p.Host+"/", nil)
	if err != nil {
		return ob
	}
	res, err := client.Do(req)
	if err != nil {
		ob.TLS = "unverified"
		return ob
	}
	defer res.Body.Close()
	ob.TLS = "verified"
	if res.TLS != nil && len(res.TLS.PeerCertificates) > 0 {
		ob.Expires = res.TLS.PeerCertificates[0].NotAfter.UTC().Format(time.RFC3339)
	}
	ob.SeenVersion = res.Header.Get("X-YWHA-Version")
	if len(ob.SeenVersion) > 64 {
		ob.SeenVersion = ""
	}
	ob.Route = "mismatch"
	if ob.SeenVersion == p.ExpectedVersion && res.StatusCode >= 200 && res.StatusCode < 400 {
		ob.Route = "verified"
	}
	return ob
}
func (a *app) checkDomains(ctx context.Context) {
	rows, err := a.db.QueryContext(ctx, `SELECT p.id,p.hostname,coalesce(p.active,'') FROM projects p LEFT JOIN domain_checks c ON c.project=p.id WHERE c.project IS NULL OR c.requested=1 OR c.observed<unixepoch()-600 LIMIT 1`)
	if err != nil {
		return
	}
	var next domainView
	available := rows.Next()
	if available {
		err = rows.Scan(&next.Project, &next.Host, &next.ExpectedVersion)
	}
	rows.Close()
	if !available || err != nil {
		return
	}
	seen := a.inspectDomain(ctx, next)
	raw, err := json.Marshal(seen)
	if err != nil {
		return
	}
	_, _ = a.db.ExecContext(ctx, `INSERT INTO domain_checks(project,requested,payload,observed) VALUES(?,0,?,unixepoch()) ON CONFLICT(project) DO UPDATE SET requested=0,payload=excluded.payload,observed=excluded.observed`, next.Project, string(raw))
}
func (a *app) domainPage(w http.ResponseWriter, r *http.Request, v view) {
	v.Page = "domains"
	rows, err := a.db.QueryContext(r.Context(), `SELECT p.id,p.name,p.hostname,coalesce(p.active,''),coalesce(c.payload,'{}') FROM projects p LEFT JOIN domain_checks c ON p.id=c.project ORDER BY p.hostname`)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d domainView
		var raw string
		if err := rows.Scan(&d.Project, &d.Name, &d.Host, &d.ExpectedVersion, &raw); err != nil {
			serverError(w, err)
			return
		}
		if err = json.Unmarshal([]byte(raw), &d.Observation); err != nil {
			serverError(w, err)
			return
		}
		v.Domains = append(v.Domains, d)
	}
	if err := rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	render(w, v, 200)
}
func (d domainView) Ready() bool {
	return d.ExpectedVersion != "" && d.Observation.TLS == "verified" && d.Observation.Route == "verified" && d.Observation.SeenVersion == d.ExpectedVersion
}
func (a *app) recheckDomain(w http.ResponseWriter, r *http.Request, v view) {
	if _, err := a.db.ExecContext(r.Context(), `INSERT INTO domain_checks(project) SELECT id FROM projects WHERE id=? ON CONFLICT(project) DO UPDATE SET requested=1`, r.PathValue("project")); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/domains", http.StatusSeeOther)
}
func (a *app) settingsPage(w http.ResponseWriter, r *http.Request, v view) {
	v.Page = "settings"
	ctx := r.Context()
	v.Expected4 = a.getSetting(ctx, "expected_ipv4")
	v.Expected6 = a.getSetting(ctx, "expected_ipv6")
	v.PanelHost = a.getSetting(ctx, "panel_host")
	v.Version = version
	if r.Method == "GET" {
		render(w, v, 200)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	fail := func(pt, en string) { v.Error = v.T(pt, en); render(w, v, http.StatusUnprocessableEntity) }
	updates := map[string]string{}
	actual := strings.TrimSpace(r.PostForm.Get("panel_host"))
	if actual != "" {
		normalized, err := domain(actual)
		if err != nil {
			fail("Informe um domínio válido para o painel.", "Enter a valid panel domain.")
			return
		}
		actual = normalized
	}
	updates["panel_host"] = actual
	for i, name := range []string{"expected_ipv4", "expected_ipv6"} {
		text := strings.TrimSpace(r.PostForm.Get(name))
		if text != "" {
			ip, err := netip.ParseAddr(text)
			if err != nil || !safePublic(ip) || ip.Is4() != (i == 0) || ip.Is4In6() {
				fail("Informe um IP público na família indicada.", "Enter a public IP address in the indicated family.")
				return
			}
			text = ip.String()
		}
		updates[name] = text
	}
	lang := r.PostForm.Get("language")
	if lang != "pt-BR" && lang != "en" {
		fail("Selecione um idioma válido.", "Select a valid language.")
		return
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	if actual != "" {
		var other string
		err = tx.QueryRowContext(ctx, "SELECT name FROM projects WHERE hostname=?", actual).Scan(&other)
		if err == nil {
			fail("Esse domínio está em uso pelo projeto "+other, "This domain is in use by project "+other)
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			serverError(w, err)
			return
		}
	}
	for k, v := range updates {
		if _, err = tx.ExecContext(ctx, "INSERT INTO settings VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", k, v); err != nil {
			serverError(w, err)
			return
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE owner SET language=? WHERE id=1", lang); err != nil {
		serverError(w, err)
		return
	}
	if _, err = tx.ExecContext(ctx, "UPDATE domain_checks SET requested=1"); err != nil {
		serverError(w, err)
		return
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO audit(event) VALUES('settings_updated')"); err != nil {
		serverError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}
