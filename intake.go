package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

const uploadLimit = 512 << 20
const fileLimit = 512 << 20
const expandedLimit = 2 << 30
const entryLimit = 20000

type report struct {
	Files    int
	Bytes    int64
	Ignored  int64
	Tree     []string
	Roots    []string
	Profiles []detected
}
type treeCheck struct {
	root   *os.Root
	names  map[string]string
	seen   map[string]bool
	kinds  map[string]bool
	report report
}

func newTree(root *os.Root) *treeCheck {
	return &treeCheck{root: root, names: map[string]string{}, seen: map[string]bool{}, kinds: map[string]bool{}}
}
func normalize(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimSuffix(name, "/")
	if !utf8.ValidString(name) || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, ":\x00") {
		return "", errors.New("diag.intake.path")
	}
	pieces := strings.Split(name, "/")
	if len(pieces) > 20 {
		return "", errors.New("diag.intake.depth")
	}
	for _, piece := range pieces {
		if len(piece) > 255 || strings.ContainsFunc(piece, unicode.IsControl) {
			return "", errors.New("diag.intake.name")
		}
	}
	return name, nil
}
func ignored(name string) bool {
	for _, part := range strings.Split(name, "/") {
		switch strings.ToLower(part) {
		case ".git", "__macosx", ".ds_store", "node_modules":
			return true
		}
	}
	return false
}
func (t *treeCheck) entry(name string, isDir bool) error {
	if t.seen[name] {
		return errors.New("diag.intake.duplicate")
	}
	t.seen[name] = true
	for prefix := name; prefix != "."; prefix = path.Dir(prefix) {
		key := strings.ToLower(prefix)
		if actual, ok := t.names[key]; ok && actual != prefix {
			return errors.New("diag.intake.case_collision")
		}
		kind := prefix != name || isDir
		if prior, ok := t.kinds[prefix]; ok && prior != kind {
			return errors.New("diag.intake.collision")
		}
		t.names[key] = prefix
		t.kinds[prefix] = kind
	}
	return nil
}
func (t *treeCheck) put(ctx context.Context, name string, dir bool, size int64, content func() (io.ReadCloser, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.entry(name, dir); err != nil {
		return err
	}
	if size < 0 || size > fileLimit || size > expandedLimit-t.report.Bytes {
		return errors.New("diag.intake.size")
	}
	if ignored(name) {
		t.report.Ignored++
		return nil
	}
	if strings.Count(name, "/") < 3 && len(t.report.Tree) < 120 {
		t.report.Tree = append(t.report.Tree, name)
	}
	if dir {
		return t.root.MkdirAll(name, 0755)
	}
	if err := t.root.MkdirAll(path.Dir(name), 0755); err != nil {
		return err
	}
	in, err := content()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := t.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(contextReader{ctx, in}, size+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != size {
		return errors.New("diag.intake.size_mismatch")
	}
	t.report.Files++
	t.report.Bytes += n
	if path.Base(name) == "index.html" {
		t.report.Roots = append(t.report.Roots, path.Dir(name))
	}
	return nil
}
func (t *treeCheck) summary() report {
	sort.Strings(t.report.Tree)
	sort.Slice(t.report.Roots, func(i, j int) bool {
		a, b := t.report.Roots[i], t.report.Roots[j]
		if strings.Count(a, "/") != strings.Count(b, "/") {
			return strings.Count(a, "/") < strings.Count(b, "/")
		}
		return a < b
	})
	return t.report
}

type contextReader struct {
	ctx context.Context
	in  io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}
func takeZIP(ctx context.Context, src io.ReaderAt, size int64, dst *os.Root) (report, error) {
	archive, err := zip.NewReader(src, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return report{}, fmt.Errorf("diag.intake.zip: %w", err)
	}
	if len(archive.File) > entryLimit {
		return report{}, errors.New("diag.intake.entries")
	}
	t := newTree(dst)
	var failures []error
	var expanded uint64
	for _, f := range archive.File {
		name, err := normalize(f.Name)
		mode := f.Mode()
		size := f.UncompressedSize64
		if err == nil {
			switch {
			case f.Flags&1 != 0:
				err = errors.New("diag.intake.encryption")
			case !mode.IsRegular() && !mode.IsDir():
				err = errors.New("diag.intake.special")
			case size > fileLimit || size > expandedLimit-expanded:
				err = errors.New("diag.intake.size")
			case size > 0 && (f.CompressedSize64 == 0 || (size+99)/100 > f.CompressedSize64):
				err = errors.New("diag.intake.ratio")
			default:
				expanded += size
				err = t.put(ctx, name, mode.IsDir(), int64(size), f.Open)
			}
		}
		if err != nil {
			failures = append(failures, err)
			if len(failures) >= 20 || ctx.Err() != nil {
				break
			}
		}
	}
	if len(failures) > 0 {
		return report{}, errors.Join(failures...)
	}
	return t.summary(), nil
}
func isOrdinary(info fs.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
func takeFolder(ctx context.Context, src, dst *os.Root) (report, error) {
	t := newTree(dst)
	entries := 0
	err := fs.WalkDir(src.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if rel == "." {
			return nil
		}
		entries++
		if entries > entryLimit {
			return errors.New("diag.intake.entries")
		}
		name, err := normalize(rel)
		if err != nil || name != rel {
			return errors.New("diag.intake.path")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !d.IsDir() && !isOrdinary(info) {
			return errors.New("diag.intake.special")
		}
		if d.IsDir() {
			if err := t.put(ctx, name, true, 0, nil); err != nil {
				return err
			}
			if ignored(name) {
				return fs.SkipDir
			}
			return nil
		}
		return t.put(ctx, name, false, info.Size(), func() (io.ReadCloser, error) {
			f, err := src.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return nil, err
			}
			actual, err := f.Stat()
			if err != nil || !isOrdinary(actual) || !os.SameFile(info, actual) {
				f.Close()
				return nil, errors.New("diag.intake.changed")
			}
			return f, nil
		})
	})
	return t.summary(), err
}
