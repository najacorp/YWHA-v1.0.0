package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestHousekeepingProtectsActiveArtifact(t *testing.T) {
	ctx := context.Background()
	a, err := openApp(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	sites := filepath.Join(a.data, "sites")
	t.Setenv("YWHA_SITES", sites)
	source := hexID()
	project := hexID()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err = a.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO sources(id,kind,name,report) VALUES(?,'zip','fixture','{}')", source)
	exec("INSERT INTO projects(id,name,hostname) VALUES(?,'fixture','fixture.test')", project)
	for n := 0; n < 7; n++ {
		id := fmt.Sprintf("%032x", n+1)
		exec(`INSERT INTO deployments(id,project,source,profile,public_root,spa,state,artifact_id,created)
       VALUES(?,?,?,'html','.',0,'superseded',?,unixepoch()-172800)`, id, project, source, id)
		if err = os.MkdirAll(filepath.Join(sites, id), 0750); err != nil {
			t.Fatal(err)
		}
	}
	active := fmt.Sprintf("%032x", 1)
	exec("UPDATE projects SET active=? WHERE id=?", active, project)
	exec("UPDATE deployments SET state='live' WHERE id=?", active)
	a.housekeep(ctx)
	for n := 0; n < 7; n++ {
		id := fmt.Sprintf("%032x", n+1)
		_, err = os.Stat(filepath.Join(sites, id))
		if n == 1 {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expired artifact still exists: %v", err)
			}
		} else if err != nil {
			t.Fatalf("retained artifact absent: %v", err)
		}
	}
}
