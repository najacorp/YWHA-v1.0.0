package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed build/images.lock
var imageLock string
var imageVersions = strings.Fields(imageLock)
var imageKeys = map[string]int{
	"caddy": 1, "php8.4": 3, "php8.3": 4, "php8.5": 5, "composer": 6, "node24": 7, "node22": 8, "rust": 9, "debian": 10,
}

func image(key string) string {
	if idx, ok := imageKeys[key]; ok && idx < len(imageVersions) {
		return imageVersions[idx]
	}
	return ""
}

type detected struct{ Profile, Root, Public string }
type runtimeConfig struct {
	AppRoot         string
	Public          string
	Version         string
	Port            int
	Service         string
	Health          string
	Binary          string
	Writable        []string
	BuildEnv        []string
	RunEnv          []string
	ComposerScripts bool
}

var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}
var profileRank = map[string]int{"compose": 0, "next": 1, "rust": 2, "php": 3, "html": 4}
var packageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
var readLimit = int64(4 << 20)

func fileAt(root *os.Root, name string) bool {
	s, err := root.Lstat(name)
	return err == nil && s.Mode().IsRegular()
}
func dirAt(root *os.Root, name string) bool {
	s, err := root.Lstat(name)
	return err == nil && s.IsDir()
}
func manifest(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s, err := f.Stat()
	if err != nil || !s.Mode().IsRegular() || s.Size() > readLimit {
		return nil, errors.New("diag.profile.manifest")
	}
	b, err := io.ReadAll(io.LimitReader(f, readLimit+1))
	if err != nil || int64(len(b)) > readLimit {
		return nil, errors.New("diag.profile.manifest")
	}
	return b, nil
}
func jsonAt(root *os.Root, name string, target any) error {
	b, err := manifest(root, name)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}
func composeAt(root *os.Root) string {
	for _, file := range composeFiles {
		if fileAt(root, file) {
			return file
		}
	}
	return ""
}

type nodeManifest struct {
	Dependencies    map[string]string
	DevDependencies map[string]string
	Engines         map[string]string
	Scripts         map[string]string
}

func (n nodeManifest) next() string {
	if s := n.Dependencies["next"]; s != "" {
		return s
	}
	return n.DevDependencies["next"]
}

type cargoManifest struct {
	Package struct {
		Name       string
		DefaultRun string `toml:"default-run"`
	}
	Bin       []struct{ Name string }
	Workspace struct {
		Members []string
		Exclude []string
	}
}

func cargoAt(root *os.Root) []string {
	b, err := manifest(root, "Cargo.toml")
	if err != nil {
		return nil
	}
	var m cargoManifest
	if _, err = toml.Decode(string(b), &m); err != nil {
		return nil
	}
	set := map[string]bool{}
	for _, bin := range m.Bin {
		if packageName.MatchString(bin.Name) {
			set[bin.Name] = true
		}
	}
	if packageName.MatchString(m.Package.Name) && fileAt(root, "src/main.rs") {
		set[m.Package.Name] = true
	}
	if entries, err := fs.ReadDir(root.FS(), "src/bin"); err == nil {
		for _, entry := range entries {
			name := strings.TrimSuffix(entry.Name(), ".rs")
			if (entry.IsDir() && fileAt(root, path.Join("src/bin", entry.Name(), "main.rs"))) || (!entry.IsDir() && strings.HasSuffix(entry.Name(), ".rs")) {
				if packageName.MatchString(name) {
					set[name] = true
				}
			}
		}
	}
	for _, member := range m.Workspace.Members {
		candidates, err := fs.Glob(root.FS(), member)
		if err != nil {
			continue
		}
		for _, dir := range candidates {
			excluded := false
			for _, glob := range m.Workspace.Exclude {
				if match, _ := path.Match(glob, dir); match {
					excluded = true
				}
			}
			if excluded || !dirAt(root, dir) {
				continue
			}
			data, err := manifest(root, path.Join(dir, "Cargo.toml"))
			if err != nil {
				continue
			}
			var sub cargoManifest
			if _, err = toml.Decode(string(data), &sub); err != nil {
				continue
			}
			for _, bin := range sub.Bin {
				if packageName.MatchString(bin.Name) {
					set[bin.Name] = true
				}
			}
			if packageName.MatchString(sub.Package.Name) && fileAt(root, path.Join(dir, "src/main.rs")) {
				set[sub.Package.Name] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
func phpAt(root *os.Root, dir string) bool {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".php") && fileAt(root, path.Join(dir, e.Name())) {
			return true
		}
	}
	return false
}
func profileOptions(root *os.Root) []detected {
	var picks []detected
	_ = fs.WalkDir(root.FS(), ".", func(dir string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			return nil
		}
		if ignored(dir) {
			return fs.SkipDir
		}
		here, err := root.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer here.Close()
		add := func(profile, pub string) {
			if len(picks) < 500 {
				picks = append(picks, detected{profile, dir, pub})
			}
		}
		if composeAt(here) != "" {
			add("compose", ".")
		}
		var n nodeManifest
		if jsonAt(here, "package.json", &n) == nil && n.next() != "" {
			add("next", ".")
		}
		if len(cargoAt(here)) > 0 {
			add("rust", ".")
		}
		phpFound := false
		for _, pub := range []string{"public", "web", "public_html", "."} {
			if phpAt(here, pub) || (fileAt(here, "composer.json") && dirAt(here, pub)) {
				add("php", pub)
				phpFound = true
				break
			}
		}
		if !phpFound && fileAt(here, "composer.json") {
			add("php", ".")
		}
		if fileAt(here, "index.html") {
			add("html", ".")
		}
		return nil
	})
	sort.SliceStable(picks, func(i, j int) bool {
		a, b := picks[i], picks[j]
		if a.Root == b.Root {
			return profileRank[a.Profile] < profileRank[b.Profile]
		}
		depth := func(s string) int {
			if s == "." {
				return 0
			}
			return strings.Count(s, "/") + 1
		}
		if depth(a.Root) != depth(b.Root) {
			return depth(a.Root) < depth(b.Root)
		}
		return a.Root < b.Root
	})
	return picks
}
func (r report) Choices() []detected {
	if len(r.Profiles) > 0 {
		return r.Profiles
	}
	out := make([]detected, 0, len(r.Roots))
	for _, dir := range r.Roots {
		out = append(out, detected{"html", dir, "."})
	}
	return out
}
func (d detected) Label() string {
	p := map[string]string{"html": "HTML / CSS / JS", "php": "PHP", "next": "Next.js", "rust": "Rust", "compose": "Docker Compose"}[d.Profile]
	return p + " · " + path.Join(d.Root, d.Public)
}
