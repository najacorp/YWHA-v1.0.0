package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type named struct{ ID, Name, Host, State, Active string }
type stageView struct {
	ID     string
	Report report
}

var idPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var allowedProfiles = map[string]bool{"html": true, "php": true, "next": true, "rust": true, "compose": true}

func domain(s string) (string, error) {
	hostname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if len(hostname) > 253 || !strings.Contains(hostname, ".") || net.ParseIP(hostname) != nil {
		return "", errors.New("diag.domain.invalid")
	}
	for _, label := range strings.Split(hostname, ".") {
		if !labelPattern.MatchString(label) {
			return "", errors.New("diag.domain.invalid")
		}
	}
	if hostname == strings.ToLower(env("YWHA_PUBLIC_ADDRESS", "127.0.0.1")) {
		return "", errors.New("diag.domain.reserved")
	}
	return hostname, nil
}

func findFolders(root *os.Root, prefix string, depth int, folders *[]string) {
	if depth == 0 || len(*folders) >= 200 {
		return
	}
	f, err := root.Open(prefix)
	if err != nil {
		return
	}
	entries, _ := f.ReadDir(200)
	f.Close()
	for _, d := range entries {
		if !d.IsDir() || len(*folders) >= 200 {
			continue
		}
		name := path.Join(prefix, d.Name())
		if _, err := normalize(name); err != nil || ignored(name) {
			continue
		}
		*folders = append(*folders, name)
		findFolders(root, name, depth-1, folders)
	}
}

func (a *app) publishPage(w http.ResponseWriter, r *http.Request, v view) {
	v.Page = "publish"
	if !a.selectProject(w, r, &v) {
		return
	}
	if base, err := os.OpenRoot(env("YWHA_IMPORT", "import")); err == nil {
		defer base.Close()
		findFolders(base, ".", 3, &v.Folders)
	}
	render(w, v, 200)
}
func (a *app) intakePage(w http.ResponseWriter, r *http.Request, v view) {
	v.Page = "publish"
	if !a.selectProject(w, r, &v) {
		return
	}
	id := hexID()
	staging := filepath.Join(a.data, "staging")
	if err := os.MkdirAll(staging, 0750); err != nil {
		serverError(w, err)
		return
	}
	dir := filepath.Join(staging, id)
	if err := os.Mkdir(dir, 0750); err != nil {
		serverError(w, err)
		return
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	dst, err := os.OpenRoot(dir)
	if err != nil {
		serverError(w, err)
		return
	}
	defer dst.Close()
	var summary report
	var name string
	kind := r.PathValue("kind")
	r.Body = http.MaxBytesReader(w, r.Body, uploadLimit+65536)
	switch kind {
	case "zip":
		summary, name, err = uploadZIP(r, staging, dst)
	case "folder":
		summary, name, err = importFolder(w, r, dst)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		v.Error = v.Msg("the_files_did_not_pass_validation_check_the_diagnostic_and_t")
		v.Diagnostics = diagnostics(err)
		a.renderIntakeError(w, r, v, http.StatusUnprocessableEntity)
		return
	}
	summary.Profiles = profileOptions(dst)
	blob, err := json.Marshal(summary)
	if err != nil {
		serverError(w, err)
		return
	}
	if _, err = a.db.ExecContext(r.Context(), "INSERT INTO sources(id,kind,name,report) VALUES(?,?,?,?)", id, kind, name, string(blob)); err != nil {
		serverError(w, err)
		return
	}
	keep = true
	redirect := "/publish/" + id
	if v.Target.ID != "" {
		redirect += "?project=" + v.Target.ID
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}
func diagnostics(err error) []string {
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		var codes []string
		for _, child := range joined.Unwrap() {
			codes = append(codes, diagnostics(child)...)
		}
		return codes
	}
	code := strings.SplitN(err.Error(), ":", 2)[0]
	if strings.HasPrefix(code, "diag.") {
		return []string{code}
	}
	return []string{"diag.intake.read"}
}
func (a *app) renderIntakeError(w http.ResponseWriter, r *http.Request, v view, status int) {
	if root, err := os.OpenRoot(env("YWHA_IMPORT", "import")); err == nil {
		defer root.Close()
		findFolders(root, ".", 3, &v.Folders)
	}
	render(w, v, status)
}
func uploadZIP(r *http.Request, staging string, dst *os.Root) (report, string, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return report{}, "", errors.New("diag.intake.multipart")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "archive" || part.FileName() == "" {
		return report{}, "", errors.New("diag.intake.multipart")
	}
	file, err := os.CreateTemp(staging, ".upload-")
	if err != nil {
		return report{}, "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	n, err := io.Copy(file, io.LimitReader(part, uploadLimit+1))
	if err != nil || n > uploadLimit {
		return report{}, "", errors.New("diag.intake.upload_limit")
	}
	if _, err = reader.NextPart(); !errors.Is(err, io.EOF) {
		return report{}, "", errors.New("diag.intake.multipart")
	}
	result, err := takeZIP(r.Context(), file, n, dst)
	return result, part.FileName(), err
}
func importFolder(w http.ResponseWriter, r *http.Request, dst *os.Root) (report, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		return report{}, "", err
	}
	name, err := normalize(r.PostForm.Get("folder"))
	if err != nil || strings.Count(name, "/") >= 3 || ignored(name) {
		return report{}, "", errors.New("diag.intake.folder")
	}
	root, err := os.OpenRoot(env("YWHA_IMPORT", "import"))
	if err != nil {
		return report{}, "", err
	}
	defer root.Close()
	for prefix := name; prefix != "."; prefix = path.Dir(prefix) {
		info, err := root.Lstat(prefix)
		if err != nil || !info.IsDir() {
			return report{}, "", errors.New("diag.intake.folder")
		}
	}
	src, err := root.OpenRoot(name)
	if err != nil {
		return report{}, "", err
	}
	defer src.Close()
	result, err := takeFolder(r.Context(), src, dst)
	return result, name, err
}
func hexID() string { return token()[:32] }
func (a *app) showReview(w http.ResponseWriter, r *http.Request, v view) {
	a.displayReview(w, r, v, 200)
}
func (a *app) displayReview(w http.ResponseWriter, r *http.Request, v view, status int) {
	if v.Target.ID == "" && !a.selectProject(w, r, &v) {
		return
	}
	var raw string
	v.Page = "review"
	v.Stage.ID = r.PathValue("source")
	err := a.db.QueryRowContext(r.Context(), "SELECT report,name FROM sources WHERE id=?", v.Stage.ID).Scan(&raw, &v.SourceName)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if err = json.Unmarshal([]byte(raw), &v.Stage.Report); err != nil {
		serverError(w, err)
		return
	}
	render(w, v, status)
}
func (a *app) confirm(w http.ResponseWriter, r *http.Request, v view) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	source := r.PathValue("source")
	if !a.selectProject(w, r, &v) {
		return
	}
	fail := func(pt, en string) { v.Error = v.T(pt, en); a.displayReview(w, r, v, http.StatusUnprocessableEntity) }
	host, err := domain(r.PostForm.Get("host"))
	if err != nil {
		fail("Informe um domínio válido e diferente do domínio do painel.", "Enter a valid domain other than the panel domain.")
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	profile, public := r.PostForm.Get("profile"), r.PostForm.Get("root")
	if len(name) < 1 || len(name) > 80 {
		fail("Confira o nome do projeto.", "Check the project name.")
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	var existing string
	err = tx.QueryRowContext(ctx, "SELECT id FROM deployments WHERE id=?", source).Scan(&existing)
	if err == nil {
		http.Redirect(w, r, "/deployments/"+existing, http.StatusSeeOther)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		serverError(w, err)
		return
	}
	var raw string
	err = tx.QueryRowContext(ctx, "SELECT report FROM sources WHERE id=?", source).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	var summary report
	if err = json.Unmarshal([]byte(raw), &summary); err != nil {
		serverError(w, err)
		return
	}
	var pick detected
	choices := summary.Choices()
	if raw := r.PostForm.Get("choice"); raw != "" {
		i, err := strconv.Atoi(raw)
		if err == nil && i >= 0 && i < len(choices) {
			pick = choices[i]
		}
	} else {
		for _, candidate := range choices {
			if profile == candidate.Profile && public == path.Join(candidate.Root, candidate.Public) {
				pick = candidate
				break
			}
		}
	}
	if !allowedProfiles[pick.Profile] {
		fail("Selecione uma combinação de tecnologia e pasta.", "Select a technology and directory.")
		return
	}
	profile, public = pick.Profile, path.Join(pick.Root, pick.Public)
	cfg := runtimeConfig{Version: r.PostForm.Get("runtime_version"), Service: r.PostForm.Get("service"), Health: r.PostForm.Get("health"), Binary: r.PostForm.Get("binary"), Writable: strings.Fields(r.PostForm.Get("writable")), ComposerScripts: r.PostForm.Get("composer_scripts") == "1"}
	cfg.Port, _ = strconv.Atoi(r.PostForm.Get("port"))
	cfg.BuildEnv, err = parseEnv(r.PostForm.Get("vars_build"))
	if err == nil {
		cfg.RunEnv, err = parseEnv(r.PostForm.Get("vars_run"))
	}
	if err == nil {
		if !idPattern.MatchString(source) {
			http.NotFound(w, r)
			return
		}
		staged, openErr := os.OpenRoot(filepath.Join(a.data, "staging", source))
		if openErr != nil {
			err = openErr
		} else {
			err = validateRuntime(ctx, staged, pick, &cfg)
			staged.Close()
		}
	}
	if err != nil {
		v.Diagnostics = diagnostics(err)
		fail("Confira os requisitos da tecnologia selecionada.", "Check the requirements for the selected technology.")
		return
	}
	runtime, err := json.Marshal(cfg)
	if err != nil {
		serverError(w, err)
		return
	}
	var panel string
	if err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE name='panel_host'").Scan(&panel); err != nil && !errors.Is(err, sql.ErrNoRows) {
		serverError(w, err)
		return
	}
	if panel == host {
		fail("Esse domínio pertence ao painel.", "This domain belongs to the control panel.")
		return
	}
	project := v.Target.ID
	if project == "" {
		var owner string
		err = tx.QueryRowContext(ctx, "SELECT name FROM projects WHERE hostname=?", host).Scan(&owner)
		if err == nil {
			fail("Domínio já em uso pelo projeto "+owner, "Domain already in use by project "+owner)
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			serverError(w, err)
			return
		}
		project = hexID()
		if _, err = tx.ExecContext(ctx, "INSERT INTO projects(id,name,hostname) VALUES(?,?,?)", project, name, host); err != nil {
			serverError(w, err)
			return
		}
	} else {
		if host != v.Target.Host || name != v.Target.Name {
			fail("Use o nome e o domínio cadastrados para atualizar.", "Use the registered name and domain to update.")
			return
		}
		var busy bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deployments WHERE project=? AND state IN ('queued','interrupted','preparing','health_check','switching'))", project).Scan(&busy); err != nil {
			serverError(w, err)
			return
		}
		if busy {
			fail("O projeto já tem uma publicação em andamento.", "This project already has a deployment in progress.")
			return
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO deployments(id,project,source,profile,public_root,spa,state,artifact_id,runtime) VALUES(?,?,?,?,?,?,'queued',?,?)", source, project, source, profile, public, r.PostForm.Get("spa") == "1", source, string(runtime)); err != nil {
		serverError(w, err)
		return
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO events(deployment,state) VALUES(?,'queued')", source); err != nil {
		serverError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/deployments/"+source, http.StatusSeeOther)
}
func (a *app) deploymentsPage(w http.ResponseWriter, r *http.Request, v view) {
	v.Page = "deployment"
	v.Project.ID = r.PathValue("id")
	err := a.db.QueryRowContext(r.Context(), `SELECT p.name,p.hostname,d.state,coalesce(p.active,''),d.diagnostic,p.id FROM deployments d JOIN projects p ON p.id=d.project WHERE d.id=?`, v.Project.ID).Scan(&v.Project.Name, &v.Project.Host, &v.Project.State, &v.Project.Active, &v.Diagnostic, &v.Target.ID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT state FROM events WHERE deployment=? ORDER BY id", v.Project.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		if err = rows.Scan(&state); err != nil {
			serverError(w, err)
			return
		}
		v.Events = append(v.Events, state)
	}
	if err = rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	v.ActionKey = hexID()
	history, err := a.db.QueryContext(r.Context(), "SELECT id,state FROM deployments WHERE project=? AND id<>? ORDER BY rowid DESC LIMIT 20", v.Target.ID, v.Project.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	defer history.Close()
	for history.Next() {
		var p named
		if err = history.Scan(&p.ID, &p.State); err != nil {
			serverError(w, err)
			return
		}
		v.History = append(v.History, p)
	}
	if err = history.Err(); err != nil {
		serverError(w, err)
		return
	}
	render(w, v, 200)
}
func (a *app) loadProjects(r *http.Request) ([]named, error) {
	rows, err := a.db.QueryContext(r.Context(), `SELECT p.name,p.hostname,d.id,d.state,coalesce(p.active,'') FROM projects p JOIN deployments d ON d.project=p.id WHERE d.id=(SELECT id FROM deployments WHERE project=p.id ORDER BY rowid DESC LIMIT 1) ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var projects []named
	for rows.Next() {
		var p named
		if err = rows.Scan(&p.Name, &p.Host, &p.ID, &p.State, &p.Active); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, rows.Err()
}
