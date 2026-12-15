package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPortableBundleInstallsAfterSourceIsRemoved(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	entry := filepath.Join(src, "bin", "app.exe")
	if err := os.MkdirAll(filepath.Dir(entry), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("portable example"), 0600); err != nil {
		t.Fatal(err)
	}
	a := app{ID: "u.portable", Name: "Portable Test", Category: "Utility", Kind: portableKind, Root: "%LOCALAPPDATA%/Programs/Portable",
		Portable: &portableApp{Folder: extra{Source: src, Directory: true}, Entry: "bin/app.exe", Shortcut: true}}
	exe := filepath.Join(dir, "stub.exe")
	if err := os.WriteFile(exe, minimalPE(), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "portable-bundle.exe")
	log := func(string) {}
	if err := pack(context.Background(), exe, out, bundle{Label: "Test", Apps: []app{a}}, true, nil, log, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	b, err := openBundle(out)
	if err != nil || b == nil {
		t.Fatalf("opening package: %v", err)
	}
	defer b.file.Close()
	apps := b.manifest.Apps
	if apps[0].Portable.Folder.Source != "" || len(apps[0].Portable.Folder.Entries) != 3 {
		t.Fatalf("manifest recorded wrong payload: %+v", apps[0].Portable.Folder)
	}
	target := filepath.Join(dir, "install", "Portable")
	var shortcut string
	env := environment{
		root: func(context.Context, app) (string, error) { return target, nil },
		shortcut: func(_ context.Context, _ app, path string) error {
			shortcut = path
			return nil
		},
	}
	r := runApps(context.Background(), env, apps, "", install, false, b.payload, log, func(int, int) {})
	if r.done != 1 || r.failed != 0 || shortcut != filepath.Join(target, "bin", "app.exe") {
		t.Fatalf("installed=%+v shortcut=%q", r, shortcut)
	}
	data, err := os.ReadFile(shortcut)
	if err != nil || string(data) != "portable example" {
		t.Fatalf("copied contents=%q, error=%v", data, err)
	}
}

func TestPortableRejectsOverlappingPathsAndTracksFailure(t *testing.T) {
	source := t.TempDir()
	a := app{ID: "u.portable", Name: "Portable Test", Category: "Utility", Kind: portableKind,
		Portable: &portableApp{Folder: extra{Source: source, Directory: true}}, Root: "%LOCALAPPDATA%/Programs/Portable"}
	env := environment{root: func(context.Context, app) (string, error) { return filepath.Join(source, "nested"), nil }}
	var messages []string
	r := runApps(context.Background(), env, []app{a}, "", install, false, nil, func(s string) {
		messages = append(messages, s)
	}, func(int, int) {})
	if r.failed != 1 || !slices.EqualFunc(r.failedApps, []app{a}, func(x, y app) bool { return x.ID == y.ID }) {
		t.Fatalf("actual failures: %+v", r)
	}
	if !strings.Contains(strings.Join(messages, "\n"), "překrývat") {
		t.Fatalf("missing error in log: %v", messages)
	}
}
