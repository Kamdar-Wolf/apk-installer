package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoveManagedCatalogWithLocalInstallerAndFolder(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "origin")
	input := filepath.Join(base, "external")
	folder := filepath.Join(input, "Portable")
	for _, dir := range []string{root, filepath.Join(folder, "config")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	setup, ini, addon := filepath.Join(input, "setup.exe"), filepath.Join(input, "settings.ini"), filepath.Join(folder, "config", "addon.txt")
	for path, content := range map[string]string{setup: "local-installer", ini: "ini", addon: "addon"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := hashFile(setup)
	if err != nil {
		t.Fatal(err)
	}
	c := config{Schema: format, Language: "en", Apps: []app{
		{ID: "u.setup", Name: "Offline", Category: "Utility", Kind: localKind, Type: "exe", Location: setup, Interactive: true, Hash: hash,
			Extras: []extra{{Source: ini, Target: "config/settings.ini"}}},
		{ID: "u.portable", Name: "Portable", Category: "Utility", Kind: portableKind, Root: "%LOCALAPPDATA%/Programs/Portable",
			Portable: &portableApp{Folder: extra{Directory: true, Source: folder}}},
	}}
	stored, _, err := storeCatalog(root, c, false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "katalog.json"))
	if err != nil || strings.Contains(string(data), "external") || strings.Count(string(data), "Zdroje/") != 3 {
		t.Fatalf("catalog lacks relative source references: %s, %v", data, err)
	}
	again, _, err := storeCatalog(root, stored, false)
	if err != nil || again.Apps[0].Location != stored.Apps[0].Location {
		t.Fatalf("unchanged assets recopied or save failed: %v", err)
	}
	destination := filepath.Join(base, "moved")
	if err := os.Rename(root, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(input); err != nil {
		t.Fatal(err)
	}
	moved, err := readConfig(destination)
	if err != nil || moved.Language != "en" {
		t.Fatalf("cannot load moved catalog: %v", err)
	}
	for path, expected := range map[string]string{
		moved.Apps[0].Location:         "local-installer",
		moved.Apps[0].Extras[0].Source: "ini",
		filepath.Join(moved.Apps[1].Portable.Folder.Source, "config", "addon.txt"): "addon",
	} {
		got, err := os.ReadFile(path)
		if string(got) != expected || err != nil || !atOrBelow(destination, path) {
			t.Fatalf("source %q = %q, err=%v", path, got, err)
		}
	}
	var copied bytes.Buffer
	if err := copyLocalInstaller(&copied, moved.Apps[0], nil); err != nil || copied.String() != "local-installer" {
		t.Fatalf("moved local installation source: %s, %v", copied.Bytes(), err)
	}
}

func TestMigrateUnavailableSourceWithoutLosingCatalog(t *testing.T) {
	dir := t.TempDir()
	deleted := filepath.Join(dir, "no-longer-present.ini")
	c := config{Schema: format, Apps: []app{{ID: "w.Example.Example", Kind: wingetKind, Name: "Example", Category: "Utility",
		Package: "Example.Example", Extras: []extra{{Source: deleted, Target: "settings.ini"}}}}}
	if _, _, err := storeCatalog(dir, c, false); err == nil {
		t.Fatal("a new missing file should not be silently accepted")
	}
	_, missing, err := storeCatalog(dir, c, true)
	if err != nil || len(missing) != 1 || missing[0] != deleted {
		t.Fatalf("migration result: %v, %v", missing, err)
	}
	read, err := readConfig(dir)
	if err != nil || len(read.Apps) != 1 || !atOrBelow(filepath.Join(dir, sourcesDir), read.Apps[0].Extras[0].Source) {
		t.Fatalf("migration lost entry: %+v, %v", read, err)
	}
}

func TestCatalogRejectsSourceTraversal(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{"Zdroje/../../setup.exe", "../setup.exe", "data/setup.exe", "Zdroje/setup.exe:stream"} {
		_, err := catalogSources(dir, []app{{Kind: localKind, Location: path}})
		if err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}
