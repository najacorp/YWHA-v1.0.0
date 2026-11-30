package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func (a *app) selectProject(w http.ResponseWriter, r *http.Request, v *view) bool {
	id := r.URL.Query().Get("project")
	if id == "" {
		return true
	}
	if !idPattern.MatchString(id) {
		http.NotFound(w, r)
		return false
	}
	v.Target.ID = id
	err := a.db.QueryRowContext(r.Context(), "SELECT name,hostname,coalesce(active,'') FROM projects WHERE id=?", id).Scan(&v.Target.Name, &v.Target.Host, &v.Target.Active)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return false
	}
	if err != nil {
		serverError(w, err)
		return false
	}
	return true
}

func (a *app) jobAction(w http.ResponseWriter, r *http.Request, v view) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	id, action := r.PathValue("id"), r.PathValue("action")
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	var state, project, source, profile, root, artifact, active, runtime string
	var spa bool
	err = tx.QueryRowContext(ctx, `SELECT d.state,d.project,d.source,d.profile,d.public_root,d.spa,d.artifact_id,coalesce(p.active,''),d.runtime FROM deployments d JOIN projects p ON p.id=d.project WHERE d.id=?`, id).Scan(&state, &project, &source, &profile, &root, &spa, &artifact, &active, &runtime)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if action == "cancel" {
		switch state {
		case "queued", "interrupted":
			err = updateState(ctx, tx, id, "canceled", "")
		case "preparing", "health_check", "switching":
			_, err = tx.ExecContext(ctx, "UPDATE deployments SET cancel_requested=1 WHERE id=?", id)
		case "canceled":
		default:
			http.Error(w, v.Msg("the_deployment_has_already_ended"), http.StatusConflict)
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		if err = tx.Commit(); err != nil {
			serverError(w, err)
			return
		}
		http.Redirect(w, r, "/deployments/"+id, http.StatusSeeOther)
		return
	}
	key := r.PostForm.Get("key")
	if !idPattern.MatchString(key) {
		http.Error(w, "Invalid key", 400)
		return
	}
	var prior string
	err = tx.QueryRowContext(ctx, "SELECT id FROM deployments WHERE id=? AND previous_id=? AND operation=?", key, id, action).Scan(&prior)
	if err == nil {
		http.Redirect(w, r, "/deployments/"+prior, http.StatusSeeOther)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		serverError(w, err)
		return
	}
	switch action {
	case "retry":
		if state != "failed" && state != "canceled" {
			http.Error(w, v.Msg("this_deployment_cannot_be_retried"), http.StatusConflict)
			return
		}
		artifact = key
	case "rollback":
		if state != "superseded" || active == "" {
			http.Error(w, v.Msg("select_a_previous_version"), http.StatusConflict)
			return
		}
		var retained bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (
    SELECT artifact_id FROM deployments WHERE project=? AND state IN ('live','superseded')
    GROUP BY artifact_id ORDER BY max(rowid) DESC LIMIT 5
   ) WHERE artifact_id=?)`, project, artifact).Scan(&retained)
		if err != nil {
			serverError(w, err)
			return
		}
		if !retained {
			http.Error(w, v.T("Esta versão saiu da retenção.", "This version is outside the retention window."), http.StatusConflict)
			return
		}

	default:
		http.NotFound(w, r)
		return
	}
	var busy bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deployments WHERE project=? AND state IN ('queued','interrupted','preparing','health_check','switching'))", project).Scan(&busy)
	if err != nil {
		serverError(w, err)
		return
	}
	if busy {
		http.Error(w, v.Msg("this_project_already_has_a_deployment_in_progress"), http.StatusConflict)
		return
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO deployments(id,project,source,profile,public_root,spa,state,artifact_id,previous_id,operation,runtime) VALUES(?,?,?,?,?,?,'queued',?,?,?,?)`, key, project, source, profile, root, spa, artifact, id, action, runtime)
	if err != nil {
		serverError(w, err)
		return
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO events(deployment,state) VALUES(?,'queued')", key); err != nil {
		serverError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/deployments/"+key, http.StatusSeeOther)
}
func (a *app) jobLog(w http.ResponseWriter, r *http.Request, v view) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(a.data, "logs", id+".log"))
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	http.ServeContent(w, r, id+".log", stat.ModTime(), f)
}

type progress struct {
	State      string   `json:"state"`
	Active     string   `json:"active"`
	Diagnostic string   `json:"diagnostic"`
	Events     []string `json:"events"`
	Retry      bool     `json:"retry"`
	Done       bool     `json:"done"`
}

func (a *app) eventStream(w http.ResponseWriter, r *http.Request, v view) {
	id := r.PathValue("id")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher := http.NewResponseController(w)
	ctx := r.Context()
	end := time.NewTimer(25 * time.Second)
	defer end.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	previous := ""
	for {
		var p progress
		var state string
		err := a.db.QueryRowContext(ctx, `SELECT state, coalesce(active,''),diagnostic FROM deployments d JOIN projects p ON p.id=d.project WHERE d.id=?`, id).Scan(&state, &p.Active, &p.Diagnostic)
		if err != nil {
			if previous == "" {
				if errors.Is(err, sql.ErrNoRows) {
					http.NotFound(w, r)
				} else {
					serverError(w, err)
				}
			}
			return
		}
		p.State = v.State(state)
		p.Retry = state == "failed" || state == "canceled"
		p.Done = state == "canceled" || state == "failed" || state == "live" || state == "superseded"
		events, err := a.db.QueryContext(ctx, "SELECT state FROM events WHERE deployment=? ORDER BY id", id)
		if err != nil {
			return
		}
		for events.Next() {
			var s string
			if err = events.Scan(&s); err != nil {
				events.Close()
				return
			}
			p.Events = append(p.Events, v.State(s))
		}
		if err = events.Err(); err != nil {
			events.Close()
			return
		}
		events.Close()
		raw, err := json.Marshal(p)
		if err != nil {
			return
		}
		if string(raw) != previous {
			if _, err = fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return
			}
			if err = flusher.Flush(); err != nil {
				return
			}
			previous = string(raw)
		}
		if p.Done {
			_, _ = fmt.Fprint(w, "event: end\ndata: 1\n\n")
			_ = flusher.Flush()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-end.C:
			return
		case <-ticker.C:
		}
	}
}
