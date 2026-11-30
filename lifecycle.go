package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const phases = "('preparing','health_check','switching')"

func (a *app) claimJob(ctx context.Context, html, runtime, expire bool) (deployment, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return deployment{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id,attempts,cancel_requested FROM deployments WHERE state IN `+phases+` AND coalesce(lease_until,0)<=unixepoch() AND ?`, expire)
	if err != nil {
		return deployment{}, err
	}
	type expiry struct {
		id            string
		tries, cancel int
	}
	var expired []expiry
	for rows.Next() {
		var e expiry
		if err = rows.Scan(&e.id, &e.tries, &e.cancel); err != nil {
			rows.Close()
			return deployment{}, err
		}
		expired = append(expired, e)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return deployment{}, err
	}
	rows.Close()
	for _, e := range expired {
		state, diag := "interrupted", "diag.job.interrupted"
		if e.tries >= 3 {
			state, diag = "failed", "diag.job.attempts"
		}
		if e.cancel != 0 {
			state, diag = "canceled", ""
		}
		if err = updateState(ctx, tx, e.id, state, diag); err != nil {
			return deployment{}, err
		}
	}
	var d deployment
	err = tx.QueryRowContext(ctx, `SELECT d.id,d.project,d.source,d.public_root,p.hostname,d.spa,d.artifact_id,d.operation,d.profile,d.runtime FROM deployments d JOIN projects p ON p.id=d.project WHERE d.state IN ('queued','interrupted') AND ((d.profile='html' AND ?) OR (d.profile<>'html' AND ?)) ORDER BY d.rowid LIMIT 1`, html, runtime).Scan(&d.ID, &d.Project, &d.Source, &d.Root, &d.Host, &d.SPA, &d.Artifact, &d.Operation, &d.Profile, &d.Runtime)
	if errors.Is(err, sql.ErrNoRows) {
		if commitErr := tx.Commit(); commitErr != nil {
			return d, commitErr
		}
		return d, err
	}
	if err != nil {
		return d, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE deployments SET attempts=attempts+1, lease_until=unixepoch()+30 WHERE id=?", d.ID); err != nil {
		return d, err
	}
	if err = updateState(ctx, tx, d.ID, "preparing", ""); err != nil {
		return d, err
	}
	return d, tx.Commit()
}

func (a *app) runJob(parent context.Context, c *caddyClient, d deployment) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan struct{})
	watch := make(chan struct{})
	go func() {
		defer close(watch)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		heartbeat := time.Now()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				var requested bool
				err := a.db.QueryRowContext(ctx, "SELECT cancel_requested FROM deployments WHERE id=?", d.ID).Scan(&requested)
				if requested {
					cancel()
					return
				}
				if err != nil {
					if ctx.Err() == nil {
						slog.Error("watch job", "error", err)
					}
					continue
				}
				if time.Since(heartbeat) >= 10*time.Second {
					if _, err := a.db.ExecContext(ctx, "UPDATE deployments SET lease_until=unixepoch()+30 WHERE id=? AND state IN "+phases, d.ID); err != nil {
						if ctx.Err() == nil {
							slog.Error("heartbeat", "error", err)
						}
						cancel()
						return
					}
					heartbeat = time.Now()
				}
			}
		}
	}()
	a.appendLog(d.ID, "job started")
	err := a.publish(ctx, c, d)
	close(done)
	<-watch
	if err == nil {
		a.appendLog(d.ID, "route verified")
		return
	}
	a.appendLog(d.ID, err.Error())
	if d.dynamic() && d.Operation != "rollback" {
		a.stopRuntime(d, true)
	}
	if ctx.Err() == nil && !errors.Is(err, errJobCanceled) {
		slog.Error("publication failed", "deployment", d.ID, "error", err)
		return
	}
	finish, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	var requested bool
	var tries int
	if qerr := a.db.QueryRowContext(finish, "SELECT cancel_requested,attempts FROM deployments WHERE id=?", d.ID).Scan(&requested, &tries); qerr != nil {
		slog.Error("read cancellation", "error", qerr)
		return
	}
	state, diag := "interrupted", "diag.job.interrupted"
	if tries >= 3 {
		state, diag = "failed", "diag.job.attempts"
	}
	if requested {
		state, diag = "canceled", ""
	}
	if e := a.state(finish, d.ID, state, diag); e != nil {
		slog.Error("record interruption", "error", e)
	}
	if requested && d.Operation != "rollback" && idPattern.MatchString(d.Artifact) {
		_ = os.RemoveAll(filepath.Join(env("YWHA_SITES", filepath.Join(a.data, "sites")), d.Artifact))
	}
}
func (a *app) appendLog(id, msg string) {
	if !idPattern.MatchString(id) {
		return
	}
	dir := filepath.Join(a.data, "logs")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, id+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640)
	if err != nil {
		return
	}
	defer file.Close()
	// Current callers write only bounded engine diagnostics and stable state messages.
	const max = 10 << 20
	stat, err := file.Stat()
	if err != nil {
		return
	}
	if stat.Size() >= max {
		return
	}
	if len(msg) > 4096 {
		msg = msg[:4096]
	}
	_, _ = fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339), msg)
}
func (a *app) lockWorker() (*os.File, error) {
	guard, err := os.OpenFile(filepath.Join(a.data, "worker.lock"), os.O_CREATE|os.O_RDWR, 0640)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(guard.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		guard.Close()
		return nil, fmt.Errorf("worker already active or lock failed: %w", err)
	}
	return guard, nil
}
