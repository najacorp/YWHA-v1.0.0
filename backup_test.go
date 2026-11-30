package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"
)

func TestEncryptedBackupRestoresDatabaseAndFiles(t *testing.T) {
	ctx := context.Background()
	source := t.TempDir()
	a, err := openApp(ctx, filepath.Join(source, "state"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := a.issueClaim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.claim(ctx, key, "owner", "only-a-test-credential", "en"); err != nil {
		t.Fatal(err)
	}
	if err = a.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(source, "sites"), 0750); err != nil {
		t.Fatal(err)
	}
	goal := []byte("backup fixture")
	if err = os.WriteFile(filepath.Join(source, "sites", "fixture.txt"), goal, 0640); err != nil {
		t.Fatal(err)
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "key")
	if err = os.WriteFile(keyFile, []byte(id.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err = writeBackup(source, id.Recipient().String(), &archive); err != nil {
		t.Fatal(err)
	}
	closed := archive.Bytes()
	dest := t.TempDir()
	if err = restoreBackup(ctx, dest, keyFile, bytes.NewReader(closed)); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(filepath.Join(dest, "sites", "fixture.txt"))
	if err != nil || !bytes.Equal(goal, restored) {
		t.Fatalf("file not restored: %v", err)
	}
	b, err := openApp(ctx, filepath.Join(dest, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	if _, err = b.login(ctx, "owner", "only-a-test-credential"); err != nil {
		t.Fatal(err)
	}
	corrupted := append([]byte(nil), closed...)
	corrupted[len(corrupted)-1] ^= 1
	if err = restoreBackup(ctx, t.TempDir(), keyFile, bytes.NewReader(corrupted)); err == nil {
		t.Fatal("accepted corrupted encrypted archive")
	}
}
