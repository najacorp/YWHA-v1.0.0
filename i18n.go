package main

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var translations = func() *i18n.Bundle {
	bundle := i18n.NewBundle(language.BrazilianPortuguese)
	bundle.RegisterUnmarshalFunc("toml", toml.Unmarshal)
	for _, name := range []string{"active.pt-BR.toml", "active.en.toml"} {
		if _, err := bundle.LoadMessageFileFS(assets, "ui/locales/"+name); err != nil {
			panic(err)
		}
	}
	return bundle
}()

func (v view) Msg(id string) string {
	s, err := i18n.NewLocalizer(translations, v.Language).Localize(&i18n.LocalizeConfig{MessageID: id})
	if err != nil {
		slog.Error("translation", "message", id, "error", err)
	}
	return s
}
func (v view) FilesText(n int) string {
	s, err := i18n.NewLocalizer(translations, v.Language).Localize(&i18n.LocalizeConfig{MessageID: "file_count", PluralCount: n, TemplateData: map[string]any{"Count": v.Count(int64(n))}})
	if err != nil {
		slog.Error("file count translation", "error", err)
	}
	return s
}
func (v view) Count(n int64) string {
	tag := language.BrazilianPortuguese
	if v.Language == "en" {
		tag = language.English
	}
	return message.NewPrinter(tag).Sprintf("%d", n)
}
func negotiateLanguage(value string) string {
	tags, _, err := language.ParseAcceptLanguage(value)
	if err != nil {
		return "pt-BR"
	}
	for _, tag := range tags {
		code, _, _ := strings.Cut(tag.String(), "-")
		if code == "en" {
			return "en"
		}
		if code == "pt" {
			return "pt-BR"
		}
	}
	return "pt-BR"
}

func (a *app) setLanguage(w http.ResponseWriter, r *http.Request, v view) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	pref := r.PostForm.Get("language")
	if pref != "pt-BR" && pref != "en" {
		http.Error(w, "Unsupported language", http.StatusUnprocessableEntity)
		return
	}
	destination := r.PostForm.Get("return")
	u, err := url.ParseRequestURI(destination)
	if err != nil || !strings.HasPrefix(destination, "/") || strings.HasPrefix(destination, "//") || u.IsAbs() || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\r\n") {
		destination = "/"
	}
	if _, err = a.db.ExecContext(r.Context(), "UPDATE owner SET language=? WHERE id=1", pref); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}
