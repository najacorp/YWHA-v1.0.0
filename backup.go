package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
)

const backupFormat = 1

type backupEntry struct {
	Path     string `json:"path"`
	Kind     byte   `json:"kind"`
	Mode     int64  `json:"mode"`
	UID, GID int
	Size     int64  `json:"size"`
	Hash     string `json:"sha256,omitempty"`
	Link     string `json:"link,omitempty"`
}
type backupManifest struct {
	Format  int           `json:"format"`
	Version string        `json:"version"`
	Date    string        `json:"date"`
	Files   []backupEntry `json:"files"`
}

func included(name string) bool {
	top, _, _ := strings.Cut(name, "/")
	switch top {
	case "state", "sites", "proxy", "proxy-config", "volumes":
		return true
	}
	return false
}
func safeArchiveName(name string) bool {
	if !included(name) || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, ":\\\x00") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if len(part) > 255 {
			return false
		}
	}
	return len(name) <= 4096
}
func safeLink(name, target string) bool {
	if target == "" || path.IsAbs(target) || strings.ContainsAny(target, ":\\\x00") {
		return false
	}
	dest := path.Clean(path.Join(path.Dir(name), target))
	top, _, _ := strings.Cut(name, "/")
	return dest == top || strings.HasPrefix(dest, top+"/")
}
func backupInventory(root *os.Root) (backupManifest, error) {
	m := backupManifest{Format: backupFormat, Version: version, Date: time.Now().UTC().Format(time.RFC3339)}
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if !included(name) || name == "state/worker.lock" || strings.Contains(name, "/.work-") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !safeArchiveName(name) {
			return fmt.Errorf("invalid backup path %q", name)
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		e := backupEntry{Path: name, Mode: int64(i.Mode().Perm())}
		if stat, ok := i.Sys().(*syscall.Stat_t); ok {
			e.UID, e.GID = int(stat.Uid), int(stat.Gid)
		}
		switch {
		case i.IsDir():
			e.Kind = tar.TypeDir
		case i.Mode()&os.ModeSymlink != 0:
			e.Kind = tar.TypeSymlink
			e.Link, err = root.Readlink(name)
			if err != nil {
				return err
			}
			if !safeLink(name, e.Link) {
				return fmt.Errorf("unsafe backup symbolic link %q", name)
			}
		case i.Mode().IsRegular():
			e.Kind = tar.TypeReg
			f, err := root.Open(name)
			if err != nil {
				return err
			}
			h := sha256.New()
			n, err := io.Copy(h, f)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			if n != i.Size() {
				return fmt.Errorf("backup file size changed: %q", name)
			}
			e.Size = n
			e.Hash = hex.EncodeToString(h.Sum(nil))
		default:
			return fmt.Errorf("unsupported backup entry %q", name)
		}
		m.Files = append(m.Files, e)
		if len(m.Files) > 500000 {
			return errors.New("backup has too many entries")
		}
		return nil
	})
	return m, err
}
func writeBackup(data, recipient string, out io.Writer) error {
	root, err := os.OpenRoot(data)
	if err != nil {
		return err
	}
	defer root.Close()
	if !fileAt(root, "state/ywha.db") {
		return errors.New("installation database not found")
	}
	m, err := backupInventory(root)
	if err != nil {
		return err
	}
	meta, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(meta) > 96<<20 {
		return errors.New("backup manifest exceeds 96 MiB")
	}
	var encrypted io.WriteCloser
	if recipient != "" {
		r, err := age.ParseX25519Recipient(recipient)
		if err != nil {
			return err
		}
		encrypted, err = age.Encrypt(out, r)
		if err != nil {
			return err
		}
		out = encrypted
	}
	z := gzip.NewWriter(out)
	tw := tar.NewWriter(z)
	if err = tw.WriteHeader(&tar.Header{Name: "YWHA-MANIFEST.json", Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(meta))}); err != nil {
		return err
	}
	if _, err = tw.Write(meta); err != nil {
		return err
	}
	for _, e := range m.Files {
		head := &tar.Header{Name: e.Path, Typeflag: e.Kind, Mode: e.Mode, Uid: e.UID, Gid: e.GID, Size: e.Size, Linkname: e.Link}
		if err = tw.WriteHeader(head); err != nil {
			return err
		}
		if e.Kind == tar.TypeReg {
			f, err := root.Open(e.Path)
			if err != nil {
				return err
			}
			h := sha256.New()
			n, err := io.Copy(io.MultiWriter(tw, h), f)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			if n != e.Size || hex.EncodeToString(h.Sum(nil)) != e.Hash {
				return fmt.Errorf("backup changed during snapshot: %q", e.Path)
			}
		}
	}
	if err = tw.Close(); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	if encrypted != nil {
		return encrypted.Close()
	}
	return nil
}
func checkManifest(m backupManifest, dest string) error {
	if m.Format != backupFormat || len(m.Files) == 0 || len(m.Files) > 500000 {
		return errors.New("unsupported backup format")
	}
	available := int64(0)
	var disk syscall.Statfs_t
	if err := syscall.Statfs(dest, &disk); err != nil {
		return err
	}
	available = int64(disk.Bavail * uint64(disk.Bsize))
	names := map[string]byte{}
	for _, e := range m.Files {
		if !safeArchiveName(e.Path) || e.Size < 0 || e.Size > available || e.Mode&^0777 != 0 || e.UID < 0 || e.GID < 0 || e.UID > 1<<31-1 || e.GID > 1<<31-1 {
			return errors.New("invalid entry or insufficient space for backup")
		}
		if _, exists := names[e.Path]; exists {
			return errors.New("duplicate backup entry")
		}
		if parent := path.Dir(e.Path); parent != "." && names[parent] != tar.TypeDir {
			return errors.New("backup entry has no directory parent")
		}
		names[e.Path] = e.Kind
		switch e.Kind {
		case tar.TypeReg:
			hexDigest, err := hex.DecodeString(e.Hash)
			if len(hexDigest) != sha256.Size || err != nil {
				return errors.New("invalid backup hash")
			}
		case tar.TypeDir:
			if e.Size != 0 {
				return errors.New("directory in backup contains data")
			}
		case tar.TypeSymlink:
			if e.Size != 0 || !safeLink(e.Path, e.Link) {
				return errors.New("unsafe backup symbolic link")
			}
		default:
			return errors.New("unsupported archive item")
		}
		available -= e.Size
	}
	if names["state/ywha.db"] != tar.TypeReg {
		return errors.New("backup database missing")
	}
	return nil
}
func restoreBackup(ctx context.Context, dir, keyFile string, input io.Reader) error {
	if keyFile != "" {
		f, err := os.Open(keyFile)
		if err != nil {
			return err
		}
		defer f.Close()
		ids, err := age.ParseIdentities(io.LimitReader(f, 65536))
		if err != nil {
			return err
		}
		input, err = age.Decrypt(input, ids...)
		if err != nil {
			return err
		}
	}
	z, err := gzip.NewReader(input)
	if err != nil {
		return err
	}
	defer z.Close()
	z.Multistream(false)
	reader := tar.NewReader(z)
	first, err := reader.Next()
	if err != nil || first.Name != "YWHA-MANIFEST.json" || first.Typeflag != tar.TypeReg || first.Size > 96<<20 {
		return errors.New("backup manifest missing or invalid")
	}
	var m backupManifest
	data, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return err
	}
	if err = checkManifest(m, dir); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) != 0 {
		return errors.New("restore directory must be empty")
	}
	var links, dirs []backupEntry
	for _, entry := range m.Files {
		if err = ctx.Err(); err != nil {
			return err
		}
		h, err := reader.Next()
		if err != nil {
			return err
		}
		if h.Name != entry.Path || h.Typeflag != entry.Kind || h.Size != entry.Size || h.Linkname != entry.Link {
			return errors.New("archive does not match backup manifest")
		}
		switch entry.Kind {
		case tar.TypeDir:
			if err = root.Mkdir(entry.Path, 0700); err != nil {
				return err
			}
			dirs = append(dirs, entry)
		case tar.TypeSymlink:
			links = append(links, entry)
		case tar.TypeReg:
			f, err := root.OpenFile(entry.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			hash := sha256.New()
			n, copyErr := io.Copy(io.MultiWriter(f, hash), reader)
			if copyErr == nil {
				copyErr = f.Chown(entry.UID, entry.GID)
			}
			if copyErr == nil {
				copyErr = f.Chmod(fs.FileMode(entry.Mode))
			}
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if n != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.Hash {
				return fmt.Errorf("backup integrity failure: %q", entry.Path)
			}
		}
	}
	if _, err = reader.Next(); !errors.Is(err, io.EOF) {
		return errors.New("backup contains unexpected items")
	}
	if _, err = io.Copy(io.Discard, z); err != nil {
		return err
	}
	// Create symlinks after all regular files, so no extraction follows a link from the archive.
	for _, entry := range links {
		if err = root.Symlink(entry.Link, entry.Path); err != nil {
			return err
		}
		if err = root.Lchown(entry.Path, entry.UID, entry.GID); err != nil {
			return err
		}
	}
	for j := len(dirs) - 1; j >= 0; j-- {
		entry := dirs[j]
		if err = root.Chown(entry.Path, entry.UID, entry.GID); err != nil {
			return err
		}
		if err = root.Chmod(entry.Path, fs.FileMode(entry.Mode)); err != nil {
			return err
		}
	}
	url := url.URL{Scheme: "file", Path: filepath.Join(dir, "state", "ywha.db"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", url.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var check string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return errors.New("restored SQLite integrity check failed")
	}
	migrationFiles, err := assets.ReadDir("migrations")
	if err != nil {
		return err
	}
	maxVersion := 0
	for _, file := range migrationFiles {
		prefix, _, _ := strings.Cut(file.Name(), "_")
		n, err := strconv.Atoi(prefix)
		if err != nil {
			return err
		}
		maxVersion = max(maxVersion, n)
	}
	var snapshotVersion int
	if err = db.QueryRowContext(ctx, "SELECT coalesce(max(version_id),0) FROM goose_db_version WHERE is_applied=1").Scan(&snapshotVersion); err != nil {
		return err
	}
	if snapshotVersion > maxVersion {
		return errors.New("backup database requires a newer YWHA binary")
	}

	return nil
}
func backupAdmin(ctx context.Context, args []string) (bool, error) {
	if len(args) < 1 {
		return false, nil
	}
	value := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	switch args[0] {
	case "backup-write":
		if value(1) == "" || len(args) > 3 {
			return true, errors.New("usage: ywha admin backup-write DIRECTORY [AGE_RECIPIENT]")
		}
		return true, writeBackup(args[1], value(2), os.Stdout)
	case "backup-extract":
		if value(1) == "" || len(args) > 3 {
			return true, errors.New("usage: ywha admin backup-extract DIRECTORY [KEY_FILE]")
		}
		return true, restoreBackup(ctx, args[1], value(2), os.Stdin)
	}
	return false, nil
}
