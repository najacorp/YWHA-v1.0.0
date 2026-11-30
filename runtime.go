package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
)

type composerManifest struct{ Require map[string]string }

var phpExtensions = keys("ctype curl dom fileinfo filter iconv intl mbstring openssl pdo pdo_sqlite pdo_mysql pdo_pgsql mysqli sqlite3 gd zip bcmath exif opcache xml simplexml session sodium")
var buildVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func parseEnv(s string) ([]string, error) {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !buildVariable.MatchString(key) || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return nil, errors.New("diag.profile.variables")
		}
		if key == "PATH" || key == "HOME" || key == "LD_PRELOAD" || key == "LD_LIBRARY_PATH" || key == "PORT" || key == "HOSTNAME" {
			return nil, errors.New("diag.profile.reserved_variable")
		}
		out = append(out, line)
	}
	if len(out) > 64 {
		return nil, errors.New("diag.profile.variables")
	}
	return out, nil
}
func validateRuntime(ctx context.Context, project *os.Root, pick detected, opts *runtimeConfig) error {
	opts.AppRoot, opts.Public = pick.Root, pick.Public
	if opts.Health == "" {
		opts.Health = "/"
	}
	if len(opts.Health) > 200 || !strings.HasPrefix(opts.Health, "/") || strings.HasPrefix(opts.Health, "//") || strings.ContainsAny(opts.Health, "\r\n\t?# ") {
		return errors.New("diag.profile.health_path")
	}
	root, err := project.OpenRoot(pick.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	switch pick.Profile {
	case "html":
		return nil
	case "php":
		opts.Port = 8080
		if opts.Version == "" {
			opts.Version = "php8.4"
			var c composerManifest
			if jsonAt(root, "composer.json", &c) == nil {
				ver := strings.TrimSpace(c.Require["php"])
				if ver == "8.3" || strings.HasPrefix(ver, "8.3.") || strings.HasPrefix(ver, "~8.3.") {
					opts.Version = "php8.3"
				}
				if strings.HasPrefix(ver, "^8.5") || strings.HasPrefix(ver, ">=8.5") || strings.HasPrefix(ver, "8.5") {
					opts.Version = "php8.5"
				}
			}
		}
		if opts.Version != "php8.3" && opts.Version != "php8.4" && opts.Version != "php8.5" {
			return errors.New("diag.profile.version")
		}
		if fileAt(root, "composer.json") {
			var c composerManifest
			if err = jsonAt(root, "composer.json", &c); err != nil {
				return errors.New("diag.php.composer")
			}
			if len(c.Require) > 0 && !fileAt(root, "composer.lock") {
				return errors.New("diag.php.lockfile")
			}
			for dep := range c.Require {
				if strings.HasPrefix(dep, "ext-") && !phpExtensions[strings.TrimPrefix(dep, "ext-")] {
					return fmt.Errorf("diag.php.extension: %s", dep)
				}
			}
		}
		for _, dir := range opts.Writable {
			if d, e := projectPath(dir); e != nil || d == "." || d != dir {
				return errors.New("diag.php.writable")
			}
		}
	case "next":
		opts.Port = 3000
		var manifest nodeManifest
		if jsonAt(root, "package.json", &manifest) != nil || manifest.next() == "" {
			return errors.New("diag.next.manifest")
		}
		if major := regexp.MustCompile(`^[^0-9]*([0-9]+)`).FindStringSubmatch(manifest.next()); len(major) == 2 {
			n, _ := strconv.Atoi(major[1])
			if n < 14 {
				return errors.New("diag.next.version")
			}
		}
		if !fileAt(root, "package-lock.json") && !fileAt(root, "pnpm-lock.yaml") {
			return errors.New("diag.next.lockfile")
		}
		if opts.Version == "" {
			opts.Version = "node24"
			if strings.Contains(manifest.Engines["node"], "<24") || strings.HasPrefix(manifest.Engines["node"], "22") {
				opts.Version = "node22"
			}
		}
		if opts.Version != "node22" && opts.Version != "node24" {
			return errors.New("diag.profile.version")
		}
	case "rust":
		opts.Port = 8080
		if !fileAt(root, "Cargo.lock") {
			return errors.New("diag.rust.lockfile")
		}
		bins := cargoAt(root)
		if opts.Binary == "" && len(bins) == 1 {
			opts.Binary = bins[0]
		}
		found := false
		for _, bin := range bins {
			if bin == opts.Binary {
				found = true
				break
			}
		}
		if !found {
			return errors.New("diag.rust.binary")
		}
		if fileAt(root, "rust-toolchain.toml") {
			b, err := manifest(root, "rust-toolchain.toml")
			if err != nil {
				return err
			}
			var toolchain struct{ Toolchain struct{ Channel string } }
			if _, err = toml.Decode(string(b), &toolchain); err != nil {
				return errors.New("diag.rust.toolchain")
			}
			if ch := toolchain.Toolchain.Channel; ch != "" && ch != "stable" && ch != "1.100.0" {
				return errors.New("diag.rust.toolchain")
			}
		}
		opts.Version = "rust"
	case "compose":
		spec, err := parseCompose(ctx, root)
		if err != nil {
			return err
		}
		if err = composeTarget(spec, opts); err != nil {
			return err
		}
	default:
		return errors.New("diag.profile.unsupported")
	}
	return nil
}
func (d deployment) runtimeConfig() (runtimeConfig, error) {
	var cfg runtimeConfig
	if d.Runtime != "" {
		if err := json.Unmarshal([]byte(d.Runtime), &cfg); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}
func (d deployment) dynamic() bool { return d.Profile != "" && d.Profile != "html" }
func (d deployment) backend() (string, error) {
	cfg, err := d.runtimeConfig()
	if err != nil {
		return "", err
	}
	if cfg.Port < 1 || cfg.Port > 65535 || !idPattern.MatchString(d.Artifact) {
		return "", errors.New("diag.runtime.target")
	}
	name := "ywha-" + d.Artifact
	if d.Profile == "compose" {
		if !serviceName.MatchString(cfg.Service) {
			return "", errors.New("diag.runtime.target")
		}
		name = composeAlias(d.Artifact, cfg.Service)
	}
	return fmt.Sprintf("%s:%d", name, cfg.Port), nil
}
func redact(msg string, envs []string) string {
	for _, e := range envs {
		_, v, _ := strings.Cut(e, "=")
		if v != "" {
			msg = strings.ReplaceAll(msg, v, "[redacted]")
		}
	}
	return msg
}

type cappedOutput struct {
	b         bytes.Buffer
	max       int
	truncated bool
}

func (c *cappedOutput) Write(p []byte) (int, error) {
	capacity := c.max - c.b.Len()
	if len(p) > capacity {
		c.truncated = true
	}
	if capacity > len(p) {
		capacity = len(p)
	}
	_, _ = c.b.Write(p[:capacity])
	return len(p), nil
}

type dockerEngine struct {
	run func(context.Context, ...string) (string, error)
}

func engine() dockerEngine {
	return dockerEngine{run: func(ctx context.Context, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "docker", args...)
		out := &cappedOutput{max: 96 << 10}
		cmd.Stdout = out
		cmd.Stderr = out
		err := cmd.Run()
		text := strings.TrimSpace(out.b.String())
		if out.truncated {
			text += "\n[output truncated]"
		}
		return text, err
	}}
}
func (e dockerEngine) check(ctx context.Context, args ...string) error {
	result, err := e.run(ctx, args...)
	if err != nil {
		return fmt.Errorf("docker %s: %w: %s", args[0], err, result)
	}
	return nil
}
func (a *app) hostRoot(ctx context.Context, e dockerEngine) (string, error) {
	if host := os.Getenv("YWHA_HOST_STATE"); host != "" && filepath.IsAbs(host) {
		return host, nil
	}
	who, err := os.Hostname()
	if err != nil {
		return "", err
	}
	s, err := e.run(ctx, "inspect", "--format", `{{range .Mounts}}{{if eq .Destination "/state"}}{{.Source}}{{end}}{{end}}`, who)
	if err != nil || !filepath.IsAbs(s) || strings.ContainsAny(s, "\n\r,") {
		return "", errors.New("diag.runtime.host_mount")
	}
	return s, nil
}
func (a *app) ensureImage(ctx context.Context, e dockerEngine, ref string) error {
	if ref == "" {
		return errors.New("diag.profile.image")
	}
	if _, err := e.run(ctx, "image", "inspect", ref); err == nil {
		return nil
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(a.data, &stat); err != nil {
		return err
	}
	if stat.Bavail*uint64(stat.Bsize) < max(2<<30, stat.Blocks*uint64(stat.Bsize)/10) {
		return errors.New("diag.disk.insufficient")
	}
	if _, err := e.run(ctx, "pull", ref); err != nil {
		return fmt.Errorf("diag.runtime.pull: %w", err)
	}
	return nil
}
func (a *app) runtimeArtifact(ctx context.Context, e dockerEngine, d deployment) error {
	cfg, err := d.runtimeConfig()
	if err != nil {
		return err
	}
	if !idPattern.MatchString(d.Artifact) || !idPattern.MatchString(d.Source) {
		return errors.New("diag.runtime.id")
	}
	parent := filepath.Join(a.data, "runtime")
	work := filepath.Join(parent, d.Artifact)
	if fileAtFS(filepath.Join(work, ".ywha-ready")) && (d.Profile != "php" || fileAtFS(filepath.Join(work, ".ywha-frankenphp"))) {
		return nil
	}
	if d.Operation == "rollback" {
		return errors.New("diag.publish.artifact_missing")
	}
	if err = os.MkdirAll(parent, 0750); err != nil {
		return err
	}
	if err = os.RemoveAll(work); err != nil {
		return err
	}
	if err = os.Mkdir(work, 0750); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(work)
		}
	}()
	project, err := os.OpenRoot(filepath.Join(a.data, "staging", d.Source))
	if err != nil {
		return err
	}
	defer project.Close()
	src, err := project.OpenRoot(cfg.AppRoot)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenRoot(work)
	if err != nil {
		return err
	}
	defer dst.Close()
	if _, err = takeFolder(ctx, src, dst); err != nil {
		return err
	}
	if err = validateRuntime(ctx, project, detected{d.Profile, cfg.AppRoot, cfg.Public}, &cfg); err != nil {
		return err
	}
	host, err := a.hostRoot(ctx, e)
	if err != nil {
		return err
	}
	hostWork := filepath.Join(host, "runtime", d.Artifact)
	build := func(timeout time.Duration, ref string, envs []string, cmd ...string) error {
		buildCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := a.ensureImage(buildCtx, e, ref); err != nil {
			return err
		}
		name := "ywha-build-" + d.Artifact
		defer func() {
			bg, stop := context.WithTimeout(context.Background(), 8*time.Second)
			defer stop()
			_, _ = e.run(bg, "rm", "-f", name)
		}()
		_, _ = e.run(buildCtx, "rm", "-f", name)
		args := []string{"run", "--rm", "--name", name, "--label", "ywha.managed=true", "--label", "ywha.installation=" + env("YWHA_INSTALLATION", "ywha"), "--user", "10001:10001", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "1536m", "--cpus", "1.5", "--pids-limit", "256", "--mount", "type=bind,src=" + hostWork + ",dst=/app", "--workdir", "/app", "--env", "HOME=/tmp"}
		for _, envVal := range envs {
			args = append(args, "--env", envVal)
		}
		args = append(args, ref)
		args = append(args, cmd...)
		output, err := e.run(buildCtx, args...)
		if output != "" {
			a.appendLog(d.ID, redact(output, append(append([]string(nil), cfg.BuildEnv...), cfg.RunEnv...)))
		}
		if errors.Is(buildCtx.Err(), context.DeadlineExceeded) {
			return errors.New("diag.build.timeout")
		}
		if err != nil {
			if exit := new(exec.ExitError); errors.As(err, &exit) && exit.ExitCode() == 137 {
				return errors.New("diag.build.oom")
			}
			return errors.New("diag.build.failed")
		}
		return nil
	}
	switch d.Profile {
	case "php":
		// The upstream binary carries a low-port capability. Copy it without extended
		// attributes so the production container can enforce cap_drop=ALL.
		if err = a.ensureImage(ctx, e, image(cfg.Version)); err != nil {
			return err
		}
		if err = e.check(ctx, "run", "--rm", "--user", "10001:10001", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--network", "none", "--pids-limit", "32", "--mount", "type=bind,src="+hostWork+",dst=/app", "--entrypoint", "/bin/cp", image(cfg.Version), "/usr/local/bin/frankenphp", "/app/.ywha-frankenphp"); err != nil {
			return err
		}

		if fileAt(dst, "composer.json") {
			args := []string{"install", "--no-dev", "--optimize-autoloader", "--no-interaction", "--no-progress", "--no-plugins"}
			if !cfg.ComposerScripts {
				args = append(args, "--no-scripts")
			}
			if err = build(15*time.Minute, image("composer"), nil, args...); err != nil {
				return err
			}
		}
		public := "/app"
		if cfg.Public != "." {
			clean, err := projectPath(cfg.Public)
			if err != nil || strings.ContainsAny(clean, "\"{}") {
				return errors.New("diag.php.public")
			}
			public = path.Join(public, clean)
		}
		caddy := fmt.Sprintf("{\n frankenphp\n admin off\n auto_https off\n}\n:8080 {\n root * %q\n php_server\n}\n", public)
		if err = os.WriteFile(filepath.Join(work, ".ywha.Caddyfile"), []byte(caddy), 0640); err != nil {
			return err
		}
		ini := "display_errors=Off\nexpose_php=Off\nmemory_limit=128M\nupload_max_filesize=32M\npost_max_size=36M\nlog_errors=On\nerror_log=/dev/stderr\n"
		if err = os.WriteFile(filepath.Join(work, ".ywha.php.ini"), []byte(ini), 0640); err != nil {
			return err
		}
	case "next":
		envs := append([]string{"NEXT_TELEMETRY_DISABLED=1"}, cfg.BuildEnv...)
		if fileAt(dst, "package-lock.json") {
			if err = build(15*time.Minute, image(cfg.Version), envs, "npm", "ci", "--no-audit", "--no-fund"); err != nil {
				return err
			}
		} else {
			if err = build(15*time.Minute, image(cfg.Version), envs, "corepack", "pnpm", "install", "--frozen-lockfile"); err != nil {
				return err
			}
		}
		if err = build(15*time.Minute, image(cfg.Version), envs, "node", "node_modules/next/dist/bin/next", "build"); err != nil {
			return err
		}
		if fileAt(dst, ".next/standalone/server.js") {
			for _, item := range [][2]string{{"public", ".next/standalone/public"}, {".next/static", ".next/standalone/.next/static"}} {
				if dirAt(dst, item[0]) {
					if err = copyTree(filepath.Join(work, item[0]), filepath.Join(work, item[1])); err != nil {
						return err
					}
				}
			}
		}
	case "rust":
		if err = build(30*time.Minute, image("rust"), []string{"CARGO_BUILD_JOBS=1", "CARGO_HOME=/app/.ywha-cargo"}, "cargo", "build", "--locked", "--release", "--bin", cfg.Binary); err != nil {
			return err
		}
		if err = os.Rename(filepath.Join(work, "target", "release", cfg.Binary), filepath.Join(work, ".ywha-program")); err != nil {
			return err
		}
		for _, key := range []string{"target", ".ywha-cargo"} {
			if err = os.RemoveAll(filepath.Join(work, key)); err != nil {
				return err
			}
		}
	case "compose":
		if _, err = parseCompose(ctx, dst); err != nil {
			return err
		}
	}
	if err = os.WriteFile(filepath.Join(work, ".ywha-ready"), []byte("ready\n"), 0640); err != nil {
		return err
	}
	done = true
	return nil
}
func fileAtFS(p string) bool { info, err := os.Lstat(p); return err == nil && info.Mode().IsRegular() }
func copyTree(source, dest string) error {
	return filepath.WalkDir(source, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0750)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("diag.runtime.symlink")
		}
		file, err := os.Open(p)
		if err != nil {
			return err
		}
		defer file.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, file)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}
func networkName(d deployment) string { return "ywha-net-" + d.Artifact }

func (a *app) startRuntime(ctx context.Context, e dockerEngine, d deployment) error {
	cfg, err := d.runtimeConfig()
	if err != nil {
		return err
	}
	if _, err = d.backend(); err != nil {
		return err
	}
	netName := networkName(d)
	if _, err = e.run(ctx, "network", "inspect", netName); err != nil {
		if err = e.check(ctx, "network", "create", "--label", "ywha.managed=true", "--label", "ywha.installation="+env("YWHA_INSTALLATION", "ywha"), netName); err != nil {
			return err
		}
	}
	proxy := env("YWHA_PROXY_CONTAINER", "ywha-proxy-1")
	networks, err := e.run(ctx, "inspect", "--format", "{{json .NetworkSettings.Networks}}", proxy)
	if err != nil {
		return errors.New("diag.runtime.proxy")
	}
	var attached map[string]json.RawMessage
	if json.Unmarshal([]byte(networks), &attached) != nil {
		return errors.New("diag.runtime.proxy")
	}
	if _, yes := attached[netName]; !yes {
		if err = e.check(ctx, "network", "connect", netName, proxy); err != nil {
			return err
		}
	}
	state, err := a.hostRoot(ctx, e)
	if err != nil {
		return err
	}
	hostWork := filepath.Join(state, "runtime", d.Artifact)
	localWork := filepath.Join(a.data, "runtime", d.Artifact)
	projectData := filepath.Join(a.data, "projects", d.Project, "data")
	if err = os.MkdirAll(projectData, 0750); err != nil {
		return err
	}
	if d.Profile == "compose" {
		dir, err := os.OpenRoot(localWork)
		if err != nil {
			return err
		}
		defer dir.Close()
		spec, err := parseCompose(ctx, dir)
		if err != nil {
			return err
		}
		for _, fields := range spec.Services {
			if ref, ok := fields["image"].(string); ok && fields["build"] == nil {
				if err = a.ensureImage(ctx, e, ref); err != nil {
					return err
				}
			}
			mounts := toStrings(fields["volumes"])
			for i, v := range mounts {
				p := strings.Split(v, ":")
				if strings.HasPrefix(p[0], "./") {
					source, err := projectPath(p[0])
					if err != nil {
						return err
					}
					persistent := filepath.Join(projectData, "compose", source)
					if _, err = os.Stat(persistent); errors.Is(err, os.ErrNotExist) {
						if err = copyTree(filepath.Join(localWork, source), persistent); err != nil {
							return err
						}
					} else if err != nil {
						return err
					}
					p[0] = filepath.Join(state, "projects", d.Project, "data", "compose", source)
					mounts[i] = strings.Join(p, ":")
				}
			}
			if len(mounts) > 0 {
				fields["volumes"] = mounts
			}
		}
		raw, err := composeBytes(spec, cfg, d.Artifact, netName, d.Project)
		if err != nil {
			return err
		}
		file := filepath.Join(localWork, ".ywha.compose.json")
		if err = os.WriteFile(file, raw, 0640); err != nil {
			return err
		}
		up, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		out, err := e.run(up, composeCommand(localWork, d.Artifact, "up", "-d", "--build", "--remove-orphans")...)
		if out != "" {
			a.appendLog(d.ID, redact(out, cfg.RunEnv))
		}
		if err != nil {
			return errors.New("diag.compose.start")
		}
		return nil
	}
	name := "ywha-" + d.Artifact
	status, err := e.run(ctx, "inspect", "--format", "{{.State.Status}}", name)
	if err == nil {
		if status == "running" {
			return nil
		}
		return e.check(ctx, "start", name)
	}
	args := []string{"run", "-d", "--name", name, "--label", "ywha.managed=true", "--label", "ywha.installation=" + env("YWHA_INSTALLATION", "ywha"), "--restart", "unless-stopped", "--network", netName, "--user", "10001:10001", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,mode=1777", "--pids-limit", "256", "--workdir", "/app", "--env", "HOME=/tmp", "--mount", "type=bind,src=" + hostWork + ",dst=/app,readonly"}
	for _, envVal := range cfg.RunEnv {
		args = append(args, "--env", envVal)
	}
	var ref string
	var cmd []string
	switch d.Profile {
	case "php":
		ref = image(cfg.Version)
		args = append(args, "--memory", "256m", "--cpus", "1", "--no-healthcheck", "--tmpfs", "/config:rw,nosuid,nodev,mode=1777", "--tmpfs", "/data:rw,nosuid,nodev,mode=1777")
		args = append(args, "--mount", "type=bind,src="+filepath.Join(hostWork, ".ywha.php.ini")+",dst=/usr/local/etc/php/conf.d/99-ywha.ini,readonly")
		for _, mount := range cfg.Writable {
			clean, err := projectPath(mount)
			if err != nil || clean == "." || strings.Contains(clean, ",") {
				return errors.New("diag.php.writable")
			}
			if err = os.MkdirAll(filepath.Join(projectData, clean), 0750); err != nil {
				return err
			}
			if err = os.MkdirAll(filepath.Join(localWork, clean), 0750); err != nil {
				return err
			}
			args = append(args, "--mount", "type=bind,src="+filepath.Join(state, "projects", d.Project, "data", clean)+",dst=/app/"+clean)
		}
		cmd = []string{"/app/.ywha-frankenphp", "run", "--config", "/app/.ywha.Caddyfile", "--adapter", "caddyfile"}
	case "next":
		ref = image(cfg.Version)
		args = append(args, "--memory", "384m", "--cpus", "1", "--env", "NODE_ENV=production", "--env", "PORT=3000", "--env", "HOSTNAME=0.0.0.0", "--env", "NEXT_TELEMETRY_DISABLED=1")
		cmd = []string{"node", "node_modules/next/dist/bin/next", "start", "--hostname", "0.0.0.0"}
		if fileAtFS(filepath.Join(localWork, ".next/standalone/server.js")) {
			cmd = []string{"node", "/app/.next/standalone/server.js"}
		}
	case "rust":
		ref = image("debian")
		args = append(args, "--memory", "128m", "--cpus", "0.5", "--env", "PORT=8080")
		cmd = []string{"/app/.ywha-program"}
	default:
		return errors.New("diag.runtime.profile")
	}
	if err = a.ensureImage(ctx, e, ref); err != nil {
		return err
	}
	args = append(args, ref)
	args = append(args, cmd...)
	out, err := e.run(ctx, args...)
	if err != nil {
		return fmt.Errorf("diag.runtime.start: %s", redact(out, cfg.RunEnv))
	}
	return nil
}
func composeCommand(dir, id string, suffix ...string) []string {
	return append([]string{"compose", "--env-file", "/dev/null", "--project-directory", dir, "-f", filepath.Join(dir, ".ywha.compose.json"), "-p", "ywha-" + id}, suffix...)
}
func (a *app) stopRuntime(d deployment, remove bool) {
	if !d.dynamic() || !idPattern.MatchString(d.Artifact) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	e := engine()
	if d.Profile == "compose" {
		dir := filepath.Join(a.data, "runtime", d.Artifact)
		cmd := "stop"
		if remove {
			cmd = "down"
		}
		_, _ = e.run(ctx, composeCommand(dir, d.Artifact, cmd)...)
	} else if remove {
		_, _ = e.run(ctx, "rm", "-f", "ywha-"+d.Artifact)
	} else {
		_, _ = e.run(ctx, "stop", "ywha-"+d.Artifact)
	}
	_, _ = e.run(ctx, "network", "disconnect", networkName(d), env("YWHA_PROXY_CONTAINER", "ywha-proxy-1"))
	if remove {
		_, _ = e.run(ctx, "network", "rm", networkName(d))
	}
}
