package main

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
)

//go:embed english.tsv
var englishTSV string

var english = func() map[string]string {
	words := map[string]string{}
	for _, line := range strings.Split(englishTSV, "\n") {
		if cs, en, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "\t"); ok {
			words[cs] = en
		}
	}
	return words
}()

type languageKey struct{}

func languageContext(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, languageKey{}, lang)
}

func contextLanguage(ctx context.Context) string {
	lang, _ := ctx.Value(languageKey{}).(string)
	return lang
}

func tr(lang, cs string, args ...any) string {
	if lang == "en" {
		if en, ok := english[cs]; ok {
			cs = en
		}
	}
	if len(args) == 0 {
		return cs
	}
	return fmt.Sprintf(cs, args...)
}

func translatedError(lang, message string) string {
	if lang != "en" {
		return message
	}
	if en, ok := english[message]; ok {
		return en
	}
	if before, after, ok := strings.Cut(message, ": "); ok {
		return tr(lang, before) + ": " + translatedError(lang, after)
	}
	return message
}
