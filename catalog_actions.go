package main

import (
	"net/url"
	"path/filepath"
	"strings"
)

type installPreset struct {
	Name string   `json:"name"`
	IDs  []string `json:"ids"`
}

func catalogURLKey(value string) string {
	if !validHTTPS(value) {
		return ""
	}
	u, _ := url.Parse(value)
	u.Host = strings.ToLower(u.Host)
	if u.Port() == "443" {
		u.Host = strings.TrimSuffix(u.Host, ":443")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func sameCatalogSource(a, b app) bool {
	if a.Package != "" && b.Package != "" && strings.EqualFold(a.Package, b.Package) {
		return true
	}
	if (a.Kind == localKind || a.Kind == urlKind) && (b.Kind == localKind || b.Kind == urlKind) &&
		hashPattern.MatchString(a.Hash) && strings.EqualFold(a.Hash, b.Hash) {
		return true
	}
	if a.Kind == portableKind && b.Kind == portableKind && a.Portable != nil && b.Portable != nil {
		return strings.EqualFold(filepath.Clean(a.Portable.Folder.Source), filepath.Clean(b.Portable.Folder.Source))
	}
	if a.Kind == localKind && b.Kind == localKind && a.Location != "" && b.Location != "" {
		return strings.EqualFold(filepath.Clean(a.Location), filepath.Clean(b.Location))
	}
	if a.Kind != b.Kind || (a.Kind != urlKind && a.Kind != feedKind) {
		return false
	}
	for _, aURL := range []string{a.WebSource, a.Location} {
		key := catalogURLKey(aURL)
		if key != "" && (key == catalogURLKey(b.WebSource) || key == catalogURLKey(b.Location)) {
			return true
		}
	}
	return false
}

func updateCatalogChecks(current []string, ids []string, checked bool) []string {
	set := make(map[string]bool, len(current)+len(ids))
	if !checked {
		for _, id := range ids {
			set[id] = true
		}
	}
	out := make([]string, 0, len(current)+len(ids))
	for _, id := range current {
		if !set[id] {
			out = append(out, id)
			set[id] = true
		}
	}
	if checked {
		for _, id := range ids {
			if !set[id] {
				out = append(out, id)
				set[id] = true
			}
		}
	}
	return out
}

func liveCatalogIDs(catalog []app, ids []string) []string {
	exists := make(map[string]bool, len(catalog))
	for _, a := range catalog {
		exists[a.ID] = true
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if exists[id] {
			out = append(out, id)
			delete(exists, id)
		}
	}
	return out
}
