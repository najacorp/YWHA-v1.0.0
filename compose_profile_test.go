package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposeGuardRejectsHostAccess(t *testing.T) {
	samples := []string{
		"    ports: ['127.0.0.1:3000:3000']\n",
		"    privileged: true\n",
		"    network_mode: host\n",
		"    volumes: ['/var/run/docker.sock:/run/docker.sock']\n",
		"    env_file: ['../private.env']\n",
		"    build: {context: 'https://example.invalid'}\n",
	}
	for _, input := range samples {
		t.Run(strings.TrimSpace(input), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  web:\n    image: node:24\n"+input), 0644); err != nil {
				t.Fatal(err)
			}
			r, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if _, err = parseCompose(context.Background(), r); err == nil {
				t.Fatal("accepted an option outside the supported subset")
			}
		})
	}
}
func TestComposeGeneratedPolicyAndVolumeSurviveVersionChange(t *testing.T) {
	root, err := os.OpenRoot("samples/compose-web")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	volumes := map[string]string{}
	for _, artifact := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32)} {
		spec, err := parseCompose(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		var opts runtimeConfig
		if err = composeTarget(spec, &opts); err != nil {
			t.Fatal(err)
		}
		buff, err := composeBytes(spec, opts, artifact, "net-"+artifact, "fixed-project")
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Services map[string]struct {
				Drop     []string `json:"cap_drop"`
				Security []string `json:"security_opt"`
				Ports    []any
				Deploy   map[string]any
			}
			Volumes map[string]map[string]any
		}
		if err = json.Unmarshal(buff, &cfg); err != nil {
			t.Fatal(err)
		}
		web := cfg.Services[composeAlias(artifact, "web")]
		if len(web.Ports) > 0 || len(web.Drop) != 1 || web.Drop[0] != "ALL" || len(web.Security) != 1 || web.Security[0] != "no-new-privileges:true" || len(web.Deploy) == 0 {
			t.Fatalf("container policy missing: %+v", web)
		}
		volumes[artifact], _ = cfg.Volumes["visits"]["name"].(string)
	}
	if volumes[strings.Repeat("a", 32)] != "ywha-fixed-project-visits" || volumes[strings.Repeat("a", 32)] != volumes[strings.Repeat("b", 32)] {
		t.Fatal("named volume changed across versions")
	}
}
