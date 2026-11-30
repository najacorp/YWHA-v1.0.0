package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestLocaleParityAndTemplates(t *testing.T) {
	locales := map[string]map[string]any{}
	for _, lang := range []string{"pt-BR", "en"} {
		raw, err := assets.ReadFile("ui/locales/active." + lang + ".toml")
		if err != nil {
			t.Fatal(err)
		}
		var content map[string]any
		if err = toml.Unmarshal(raw, &content); err != nil {
			t.Fatal(err)
		}
		locales[lang] = content
	}
	for lang, entries := range locales {
		if len(entries) != len(locales["en"]) {
			t.Fatalf("%s has a different set of keys", lang)
		}
		for k := range locales["en"] {
			if _, ok := entries[k]; !ok {
				t.Errorf("%s: missing %s", lang, k)
			}
		}
	}
	references := regexp.MustCompile(`\.Msg "([a-z0-9_]+)"`)
	files, err := assets.ReadDir("ui")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".html") {
			continue
		}
		raw, err := assets.ReadFile("ui/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range references.FindAllSubmatch(raw, -1) {
			if _, ok := locales["en"][string(ref[1])]; !ok {
				t.Errorf("%s: missing %s", file.Name(), ref[1])
			}
		}
	}
	pt, en := view{Language: "pt-BR"}, view{Language: "en"}
	if pt.FilesText(1) != "1 arquivo" || pt.FilesText(1001) != "1.001 arquivos" || en.FilesText(1) != "1 file" || en.FilesText(1001) != "1,001 files" {
		t.Error("unexpected plural or number localization")
	}
	if got := negotiateLanguage("pt-BR;q=0.4, en-US;q=0.9"); got != "en" {
		t.Errorf("negotiation=%q, want en", got)
	}
}

func TestScreensRenderInBothLanguages(t *testing.T) {
	for _, lang := range []string{"pt-BR", "en"} {
		for _, page := range strings.Fields("claim login overview publish review deployment domains settings technologies") {
			t.Run(lang+"/"+page, func(t *testing.T) {
				result := httptest.NewRecorder()
				v := view{Page: page, Language: lang, User: "fixture", Stage: stageView{Report: report{Ignored: 3, Roots: []string{"."}}}}
				render(result, v, 200)
				if result.Code != 200 || !strings.Contains(result.Body.String(), "</html>") {
					t.Fatalf("page failed with HTTP %d", result.Code)
				}
			})
		}
	}
}
