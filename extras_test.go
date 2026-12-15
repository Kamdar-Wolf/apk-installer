package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogMigrationKeepsSelectionAndEdits(t *testing.T) {
	dir := t.TempDir()
	old := config{Schema: format, Schedule: "check", Locale: "cs-CZ", Selected: []string{"w.7zip.7zip"},
		Apps: []app{
			{ID: "w.7zip.7zip", Package: "7zip.7zip", Kind: wingetKind, Name: "Moje 7-Zip", Category: "Nástroje", Track: true},
			{ID: "w.VideoLAN.VLC", Package: "VideoLAN.VLC", Kind: wingetKind, Name: "VLC", Category: "Moje média", Description: "Vlastní český popis."},
			{ID: "u.extra", Kind: localKind, Name: "Vlastní nástroj", Category: "Speciální", Type: "msi", Location: filepath.Join(dir, "test.msi"), Hash: strings.Repeat("a", 64)},
		}}
	path := filepath.Join(dir, "katalog.json")
	if err := writeJSON(path, old); err != nil {
		t.Fatal(err)
	}
	got, err := readConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Apps[0].Name != old.Apps[0].Name || got.Apps[0].Category != "Archivy" || got.Apps[0].Description == "" ||
		got.Apps[1].Category != "Moje média" || got.Apps[1].Description != "Vlastní český popis." ||
		got.Apps[1].DescriptionEN == "" || got.Apps[2].Category != "Speciální" ||
		!strings.Contains(got.Apps[2].summary("en"), "MSI") ||
		got.Selected[0] != old.Selected[0] || got.Schedule != "check" || got.Locale != "cs-CZ" {
		t.Fatalf("migration lost data: %#v", got)
	}
	got.Language = "en"
	got.Apps[0].Category = "Nástroje"
	if err := writeJSON(path, got); err != nil {
		t.Fatal(err)
	}
	reread, err := readConfig(dir)
	if err != nil || reread.Language != "en" || reread.Apps[0].Category != "Nástroje" {
		t.Fatalf("saved language or edited category lost: %#v, %v", reread, err)
	}
	for _, a := range defaultCatalog() {
		if a.Description == "" || a.DescriptionEN == "" || tr("en", a.Category) == a.Category {
			t.Fatalf("missing description or category translation for %s", a.Name)
		}
	}
}

func createTestFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func expectFile(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("%s = %q; error = %v", path, data, err)
	}
}

func TestPortableExtrasCopyOnAlreadyInstalledApp(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	stub := filepath.Join(dir, "manager.exe")
	source := filepath.Join(dir, "addon")
	cfg := filepath.Join(dir, "settings.txt")
	target := filepath.Join(dir, "bundle.exe")
	createTestFile(t, stub, "pe-stub")
	createTestFile(t, cfg, "new config")
	createTestFile(t, filepath.Join(source, "nested", "data.txt"), "addon data")
	createTestFile(t, filepath.Join(source, "nested", "zero"), "")
	if err := os.Mkdir(filepath.Join(source, "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	a := app{ID: "w.Fixture.App", Name: "Fixture", Category: "Test", Kind: wingetKind, Package: "Fixture.App",
		Extras: []extra{{Source: source, Target: `Interface\AddOns\Fixture`, Directory: true},
			{Source: cfg, Target: `Config\settings.ini`, Overwrite: true}}}
	ctx := languageContext(context.Background(), "en")
	if err := pack(ctx, stub, target, bundle{Apps: []app{a}, Language: "en", Label: "test"}, false, nil, func(string) {}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	opened, err := openBundle(target)
	if err != nil || opened == nil {
		t.Fatalf("open bundle: %v", err)
	}
	defer opened.file.Close()
	if opened.manifest.Schema != bundleFormat || opened.manifest.Language != "en" || opened.manifest.Apps[0].Extras[0].Source != "" {
		t.Fatalf("invalid manifest: %#v", opened.manifest)
	}
	createTestFile(t, filepath.Join(root, "Config", "settings.ini"), "old config")
	createTestFile(t, filepath.Join(root, "Interface", "AddOns", "Fixture", "nested", "data.txt"), "user data")
	env := environment{
		winget: func(ctx context.Context, args ...string) (string, uint32, error) {
			if args[0] != "list" {
				t.Fatalf("already installed app invoked WinGet again: %v", args)
			}
			return "Name Id Version\n-------------------\nFixture Fixture.App 1.0 winget", 0, nil
		},
		root: func(ctx context.Context, a app) (string, error) { return root, nil },
	}
	var log strings.Builder
	result := runApps(ctx, env, opened.manifest.Apps, "", install, false, opened.payload,
		func(line string) { log.WriteString(line + "\n") }, func(int, int) {})
	if result.done != 1 || result.failed != 0 || !strings.Contains(log.String(), "Attachments: copied") {
		t.Fatalf("deployment failed: %#v\n%s", result, log.String())
	}
	expectFile(t, filepath.Join(root, "Config", "settings.ini"), "new config")
	expectFile(t, filepath.Join(root, "Interface", "AddOns", "Fixture", "nested", "data.txt"), "user data")
	expectFile(t, filepath.Join(root, "Interface", "AddOns", "Fixture", "nested", "zero"), "")
	if info, err := os.Stat(filepath.Join(root, "Interface", "AddOns", "Fixture", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory lost: %v", err)
	}
}

func TestExtraPathsAndAtomicHashCheck(t *testing.T) {
	for _, path := range []string{`..\outside`, `config\..\outside`, `C:\outside`, `\outside`, `config\file:zone`, "config/COM1.txt", "a. /b", "a//b"} {
		if validRelative(path) {
			t.Errorf("allowed unsafe relative path: %q", path)
		}
	}
	dir := t.TempDir()
	if got, err := expandRoot(`%LOCALAPPDATA%\App\Config`, func(name string) string { return dir }); err != nil ||
		got != filepath.Join(dir, "App", "Config") {
		t.Fatalf("root expansion: %q %v", got, err)
	}
	a := app{ID: "w.Fixture.App", Extras: []extra{
		{Target: "config.ini", Overwrite: true, Entries: []packedExtra{{Hash: strings.Repeat("0", 64)}}},
	}}
	createTestFile(t, filepath.Join(dir, "config.ini"), "existing data")
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create(extraEntryName(a, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("tampered")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := applyExtras(context.Background(), a, dir, z); err == nil {
		t.Fatal("mismatched hash accepted")
	}
	expectFile(t, filepath.Join(dir, "config.ini"), "existing data")
}

func TestExtrasRejectSelfInclusionAndDestinationLinks(t *testing.T) {
	source, root, outside := t.TempDir(), t.TempDir(), t.TempDir()
	path := filepath.Join(source, "x")
	createTestFile(t, path, "data")
	a := app{Extras: []extra{{Source: source, Target: "base", Directory: true}}}
	if !extraDestinationConflicts(a, filepath.Join(source, "out.exe")) {
		t.Fatal("bundle inside own source was accepted")
	}
	link := filepath.Join(root, "base")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, _, err := applyExtras(context.Background(), a, root, nil); err == nil {
		t.Fatal("wrote through a directory link")
	}
	if _, err := os.Stat(filepath.Join(outside, "x")); !os.IsNotExist(err) {
		t.Fatalf("found copied file outside root: %v", err)
	}
	a.Extras = []extra{{Source: path, Target: "Base/file"}, {Source: path, Target: `base\FILE`}}
	if err := validateExtras(a, false); err == nil {
		t.Fatal("case-insensitive destination collision accepted")
	}
}

func TestRetryOfAttachmentFailureDoesNotRunInstallerAgain(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "owned.ini")
	createTestFile(t, source, "custom settings")
	a := app{ID: "w.Example.Retry", Name: "Test", Kind: wingetKind, Package: "Example.Retry",
		Extras: []extra{{Source: source, Target: "new/settings.ini"}}}
	var setupRuns int
	env := environment{
		winget: func(ctx context.Context, args ...string) (string, uint32, error) {
			if args[0] == "install" {
				setupRuns++
			}
			return "", 0, nil
		},
		root: func(ctx context.Context, a app) (string, error) {
			return "", os.ErrNotExist
		},
	}
	log := func(string) {}
	progress := func(int, int) {}
	first := runApps(ctx, env, []app{a}, "", install, false, nil, log, progress)
	if first.failed != 1 || setupRuns != 1 {
		t.Fatalf("first result = %+v, setups = %d", first, setupRuns)
	}
	root := filepath.Join(dir, "installation")
	env.root = func(ctx context.Context, a app) (string, error) { return root, nil }
	retry := runApps(ctx, env, first.failedApps, "", install, false, nil, log, progress)
	if retry.failed != 0 || retry.done != 1 || setupRuns != 1 {
		t.Fatalf("retry result = %+v, setups = %d", retry, setupRuns)
	}
	expectFile(t, filepath.Join(root, "new", "settings.ini"), "custom settings")
}
