package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"go.yaml.in/yaml/v3"
)

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
var imageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./:@-]{0,254}$`)

func keys(names string) map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields(names) {
		out[name] = true
	}
	return out
}

var topCompose = keys("services volumes networks x-ywha name version")
var serviceCompose = keys("image build command entrypoint environment env_file expose volumes depends_on healthcheck restart working_dir user deploy networks labels")
var buildCompose = keys("context dockerfile")
var privateNetwork = keys("internal")

type composeSpec struct {
	Services map[string]map[string]any `yaml:"services"`
	Volumes  map[string]map[string]any `yaml:"volumes"`
	Networks map[string]map[string]any `yaml:"networks"`
	YWHA     struct {
		Service string
		Port    int
	} `yaml:"x-ywha"`
}

func parseCompose(ctx context.Context, root *os.Root) (composeSpec, error) {
	var spec composeSpec
	name := composeAt(root)
	if name == "" {
		return spec, errors.New("diag.compose.missing")
	}
	blob, err := manifest(root, name)
	if err != nil {
		return spec, err
	}
	var raw map[string]any
	if yaml.Unmarshal(blob, &raw) != nil || yaml.Unmarshal(blob, &spec) != nil || len(spec.Services) == 0 || len(spec.Services) > 24 {
		return spec, errors.New("diag.compose.parse")
	}
	for key := range raw {
		if !topCompose[key] {
			return spec, fmt.Errorf("diag.compose.forbidden: %s", key)
		}
	}
	for name, network := range spec.Networks {
		if !serviceName.MatchString(name) {
			return spec, errors.New("diag.compose.network")
		}
		for field := range network {
			if !privateNetwork[field] {
				return spec, fmt.Errorf("diag.compose.forbidden: networks.%s.%s", name, field)
			}
		}
	}
	for name, volume := range spec.Volumes {
		if !serviceName.MatchString(name) || len(volume) > 0 {
			return spec, fmt.Errorf("diag.compose.volume: %s", name)
		}
	}
	for svc, fields := range spec.Services {
		if !serviceName.MatchString(svc) || strings.HasPrefix(strings.ToLower(svc), "ywha-") {
			return spec, errors.New("diag.compose.service")
		}
		for key := range fields {
			if !serviceCompose[key] {
				return spec, fmt.Errorf("diag.compose.forbidden: services.%s.%s", svc, key)
			}
		}
		if v, ok := fields["image"]; ok {
			if name, ok := v.(string); !ok || !imageName.MatchString(name) {
				return spec, errors.New("diag.compose.image")
			}
		}
		if b, ok := fields["build"]; ok {
			contextDir, dockerfile, err := composeBuild(b)
			if err != nil || !dirAt(root, contextDir) || !fileAt(root, path.Join(contextDir, dockerfile)) {
				return spec, fmt.Errorf("diag.compose.build: %s", svc)
			}
		}
		if envs, ok := fields["env_file"]; ok {
			for _, item := range toStrings(envs) {
				clean, err := projectPath(item)
				if err != nil || !fileAt(root, clean) {
					return spec, fmt.Errorf("diag.compose.env_file: %s", svc)
				}
			}
			if len(toStrings(envs)) == 0 {
				return spec, errors.New("diag.compose.env_file")
			}
		}
		if vols, ok := fields["volumes"]; ok {
			for _, entry := range toStrings(vols) {
				parts := strings.Split(entry, ":")
				if len(parts) < 2 || len(parts) > 3 || !strings.HasPrefix(parts[1], "/") || path.Clean(parts[1]) != parts[1] || parts[1] == "/" || strings.Contains(strings.ToLower(entry), "docker.sock") {
					return spec, errors.New("diag.compose.volume")
				}
				if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
					return spec, errors.New("diag.compose.volume")
				}
				if strings.HasPrefix(parts[0], "./") {
					clean, err := projectPath(parts[0])
					if err != nil || clean == "." || !dirAt(root, clean) {
						return spec, errors.New("diag.compose.volume")
					}
				} else if _, ok := spec.Volumes[parts[0]]; !ok {
					return spec, errors.New("diag.compose.volume")
				}
			}
			if len(toStrings(vols)) == 0 {
				return spec, errors.New("diag.compose.volume")
			}
		}
		if deploy, ok := fields["deploy"]; ok {
			attrs, ok := deploy.(map[string]any)
			if !ok || len(attrs) != 1 {
				return spec, errors.New("diag.compose.deploy")
			}
			resources, ok := attrs["resources"].(map[string]any)
			if !ok || len(resources) != 1 {
				return spec, errors.New("diag.compose.deploy")
			}
			limits, ok := resources["limits"].(map[string]any)
			if !ok {
				return spec, errors.New("diag.compose.deploy")
			}
			for k := range limits {
				if k != "memory" && k != "cpus" && k != "pids" {
					return spec, errors.New("diag.compose.deploy")
				}
			}
		}
	}
	_, err = loader.LoadWithContext(ctx, types.ConfigDetails{WorkingDir: root.Name(), ConfigFiles: []types.ConfigFile{{Filename: name, Content: blob}}}, func(o *loader.Options) {
		o.SetProjectName("ywha-validation", true)
		o.ResolvePaths = false
		o.SkipInterpolation = true
		o.SkipInclude = true
		o.SkipExtends = true
		o.SkipResolveEnvironment = true
		o.SkipResolveLabels = true
	})
	if err != nil {
		return spec, fmt.Errorf("diag.compose.schema: %w", err)
	}
	return spec, nil
}
func projectPath(s string) (string, error) {
	s = strings.TrimPrefix(s, "./")
	if s == "." || s == "" {
		return ".", nil
	}
	if strings.Contains(s, "$") {
		return "", errors.New("diag.profile.path")
	}
	p, err := normalize(s)
	if err != nil || p != s || ignored(s) {
		return "", errors.New("diag.profile.path")
	}
	return p, nil
}
func composeBuild(value any) (string, string, error) {
	directory, dockerfile := ".", "Dockerfile"
	switch v := value.(type) {
	case string:
		directory = v
	case map[string]any:
		for k, v := range v {
			if !buildCompose[k] {
				return "", "", errors.New("diag.compose.build")
			}
			text, ok := v.(string)
			if !ok {
				return "", "", errors.New("diag.compose.build")
			}
			if k == "context" {
				directory = text
			} else {
				dockerfile = text
			}
		}
	default:
		return "", "", errors.New("diag.compose.build")
	}
	dir, err := projectPath(directory)
	if err != nil {
		return "", "", err
	}
	file, err := projectPath(dockerfile)
	if err != nil {
		return "", "", err
	}
	return dir, file, nil
}
func toStrings(val any) []string {
	switch v := val.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			switch typed := item.(type) {
			case string:
				out = append(out, typed)
			case int:
				out = append(out, strconv.Itoa(typed))
			default:
				return nil
			}
		}
		return out
	}
	return nil
}
func composeTarget(spec composeSpec, opts *runtimeConfig) error {
	if opts.Service == "" {
		opts.Service = spec.YWHA.Service
	}
	if opts.Port == 0 {
		opts.Port = spec.YWHA.Port
	}
	if opts.Service == "" {
		var labeled, exposed []string
		for name, fields := range spec.Services {
			if mapLabels, ok := fields["labels"].(map[string]any); ok && fmt.Sprint(mapLabels["ywha.web"]) == "true" {
				labeled = append(labeled, name)
			}
			for _, label := range toStrings(fields["labels"]) {
				if label == "ywha.web=true" {
					labeled = append(labeled, name)
				}
			}
			if len(toStrings(fields["expose"])) == 1 {
				exposed = append(exposed, name)
			}
		}
		if len(labeled) == 1 {
			opts.Service = labeled[0]
		} else if len(exposed) == 1 {
			opts.Service = exposed[0]
		} else if len(spec.Services) == 1 {
			for name := range spec.Services {
				opts.Service = name
			}
		}
	}
	service, ok := spec.Services[opts.Service]
	if !ok {
		return errors.New("diag.compose.web_service")
	}
	if opts.Port == 0 {
		if ports := toStrings(service["expose"]); len(ports) == 1 {
			opts.Port, _ = strconv.Atoi(strings.TrimSuffix(ports[0], "/tcp"))
		}
	}
	if opts.Port < 1 || opts.Port > 65535 {
		return errors.New("diag.compose.web_port")
	}
	return nil
}
func dollars(v any) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, "$", "$$")
	case map[string]any:
		for k, value := range x {
			x[k] = dollars(value)
		}
		return x
	case []any:
		for j, value := range x {
			x[j] = dollars(value)
		}
		return x
	}
	return v
}
func composeBytes(spec composeSpec, opts runtimeConfig, artifact, network, project string) ([]byte, error) {
	services := map[string]any{}
	for svc, fields := range spec.Services {
		key := composeAlias(artifact, svc)
		if depends, ok := fields["depends_on"].(map[string]any); ok {
			replacement := map[string]any{}
			for name, options := range depends {
				replacement[composeAlias(artifact, name)] = options
			}
			fields["depends_on"] = replacement
		} else if list := toStrings(fields["depends_on"]); len(list) > 0 {
			for j, name := range list {
				list[j] = composeAlias(artifact, name)
			}
			fields["depends_on"] = list
		}
		// Scoped DNS aliases preserve dependency names, but never expose a workload port.
		fields["networks"] = map[string]any{"ywha": map[string]any{"aliases": []string{key, svc}}}
		fields["container_name"] = key
		fields["cap_drop"] = []string{"ALL"}
		fields["security_opt"] = []string{"no-new-privileges:true"}
		fields["restart"] = "unless-stopped"
		fields["labels"] = map[string]string{"ywha.managed": "true", "ywha.installation": env("YWHA_INSTALLATION", "ywha")}
		fields["user"] = selectUser(fields["user"])
		var limits types.Resource
		if deploy, ok := fields["deploy"]; ok {
			buf, _ := json.Marshal(deploy)
			var d types.DeployConfig
			if err := json.Unmarshal(buf, &d); err != nil {
				return nil, errors.New("diag.compose.deploy")
			}
			if d.Resources.Limits != nil {
				limits = *d.Resources.Limits
			}
		}
		memory := "512m"
		cpus := "1.0"
		pids := 256
		if limits.MemoryBytes > 0 && limits.MemoryBytes < 512<<20 {
			memory = strconv.FormatInt(int64(limits.MemoryBytes), 10)
		}
		if limits.NanoCPUs > 0 && limits.NanoCPUs < 1 {
			cpus = strconv.FormatFloat(float64(limits.NanoCPUs), 'f', -1, 64)
		}
		if limits.Pids > 0 && limits.Pids < 256 {
			pids = int(limits.Pids)
		}
		fields["deploy"] = map[string]any{"resources": map[string]any{"limits": map[string]any{"memory": memory, "cpus": cpus, "pids": pids}}}
		services[key] = dollars(fields)
	}
	volumes := map[string]any{}
	for name := range spec.Volumes {
		volumes[name] = map[string]any{"name": "ywha-" + project + "-" + name, "labels": map[string]string{"ywha.managed": "true", "ywha.installation": env("YWHA_INSTALLATION", "ywha")}}
	}
	return json.Marshal(map[string]any{"services": services, "volumes": volumes, "networks": map[string]any{"ywha": map[string]any{"name": network, "external": true}}})
}
func selectUser(val any) string {
	if s, ok := val.(string); ok && s != "" && s != "root" && s != "0" && !strings.HasPrefix(s, "0:") {
		return s
	}
	return "10001:10001"
}
func composeAlias(id, name string) string { return "ywha-" + id + "-" + name }
