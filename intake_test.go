package main

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveDoesNotWriteOutsideStaging(t *testing.T) {
	cases := []struct {
		label string
		names []string
		mode  fs.FileMode
		want  string
	}{
		{"parent", []string{"../public/index.html"}, 0, "diag.intake.path"},
		{"backslash traversal", []string{`web\..\index.html`}, 0, "diag.intake.path"},
		{"absolute", []string{"/index.html"}, 0, "diag.intake.path"},
		{"drive", []string{"C:/index.html"}, 0, "diag.intake.path"},
		{"duplicate", []string{"index.html", "index.html"}, 0, "diag.intake.duplicate"},
		{"case collision", []string{"Assets/main.css", "assets/site.css"}, 0, "diag.intake.case_collision"},
		{"symlink", []string{"site"}, fs.ModeSymlink | 0777, "diag.intake.special"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			var b bytes.Buffer
			archive := zip.NewWriter(&b)
			for _, name := range tc.names {
				h := &zip.FileHeader{Name: name, Method: zip.Store}
				h.SetMode(tc.mode | 0644)
				file, err := archive.CreateHeader(h)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = file.Write([]byte("test fixture")); err != nil {
					t.Fatal(err)
				}
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			parent := t.TempDir()
			dest := filepath.Join(parent, "staging")
			if err := os.Mkdir(dest, 0755); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dest)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			_, err = takeZIP(context.Background(), bytes.NewReader(b.Bytes()), int64(b.Len()), root)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 1 || entries[0].Name() != "staging" {
				t.Fatalf("staging escaped: %v %v", entries, err)
			}
		})
	}
}
