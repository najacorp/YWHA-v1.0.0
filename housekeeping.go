package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Run between jobs while the worker holds its installation lock.
func (a *app) housekeep(ctx context.Context) {
	// Keep active and pending artifacts plus the five most recently published
	// distinct artifacts per project. Project data and named volumes are separate.
	rows, err := a.db.QueryContext(ctx, `WITH versions AS (
    SELECT project,artifact_id, max(rowid) AS latest FROM deployments
    WHERE state IN ('live','superseded') GROUP BY project,artifact_id
  ), retained AS (
    SELECT artifact_id, row_number() OVER (PARTITION BY project ORDER BY latest DESC) AS rank FROM versions
  )
  SELECT d.artifact_id, max(d.profile) FROM deployments d
  WHERE d.artifact_id<>'' AND d.created < unixepoch()-86400
  AND NOT EXISTS (SELECT 1 FROM retained r WHERE r.artifact_id=d.artifact_id AND r.rank<=5)
  AND NOT EXISTS (SELECT 1 FROM deployments j JOIN projects p ON p.id=j.project
   WHERE j.artifact_id=d.artifact_id AND (p.active=j.id OR j.state IN ('queued','interrupted','preparing','health_check','switching')))
  GROUP BY d.artifact_id`)
	if err != nil {
		slog.Warn("artifact maintenance", "error", err)
		return
	}
	var old []deployment
	for rows.Next() {
		var d deployment
		if err = rows.Scan(&d.Artifact, &d.Profile); err != nil {
			rows.Close()
			return
		}
		if idPattern.MatchString(d.Artifact) {
			old = append(old, d)
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return
	}
	rows.Close()
	sites := env("YWHA_SITES", filepath.Join(a.data, "sites"))
	runtimeDir := filepath.Join(a.data, "runtime")
	for _, d := range old {
		if ctx.Err() != nil {
			return
		}
		if _, err = os.Stat(filepath.Join(runtimeDir, d.Artifact)); err == nil {
			a.stopRuntime(d, true)
			_ = os.RemoveAll(filepath.Join(runtimeDir, d.Artifact))
		}
		_ = os.RemoveAll(filepath.Join(sites, d.Artifact))
	}

	keep := map[string]bool{}
	rows, err = a.db.QueryContext(ctx, `SELECT id FROM deployments WHERE created>=unixepoch()-2592000 ORDER BY rowid DESC LIMIT 20`)
	if err != nil {
		return
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			keep[id] = true
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return
	}
	rows.Close()
	dir := filepath.Join(a.data, "logs")
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			id := strings.TrimSuffix(entry.Name(), ".log")
			if idPattern.MatchString(id) && strings.HasSuffix(entry.Name(), ".log") && !keep[id] {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}

	cutoff := time.Now().Add(-24 * time.Hour)
	staging := filepath.Join(a.data, "staging")
	for _, dir := range []string{staging, sites} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			info, err := entry.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			if strings.HasPrefix(name, ".upload-") || strings.HasPrefix(name, ".work-") {
				_ = os.RemoveAll(filepath.Join(dir, name))
				continue
			}
			if dir != staging || !idPattern.MatchString(name) {
				continue
			}
			// Delete only sources never used by a deployment. SQLite serializes this
			// check with publication confirmation.
			var refs bool
			err = a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deployments WHERE source=?)", name).Scan(&refs)
			if err != nil || refs {
				continue
			}
			result, err := a.db.ExecContext(ctx, "DELETE FROM sources WHERE id=? AND created<unixepoch()-86400 AND NOT EXISTS(SELECT 1 FROM deployments WHERE source=?)", name, name)
			if err != nil {
				continue
			}
			removed, _ := result.RowsAffected()
			if removed > 0 {
				_ = os.RemoveAll(filepath.Join(dir, name))
				continue
			}
			var exists bool
			if a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sources WHERE id=?)", name).Scan(&exists) == nil && !exists {
				_ = os.RemoveAll(filepath.Join(dir, name))
			}
		}
	}
}
