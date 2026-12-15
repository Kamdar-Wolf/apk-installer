package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultCatalogAndWinGetOutput(t *testing.T) {
	if catalog := defaultCatalog(); len(catalog) == 0 || validateSet(catalog, false) != nil {
		t.Fatal("invalid default catalog")
	}
	raw := "\rloading\r\nNázev               ID                 Verze     Dostupná Zdroj\r\n" +
		"-----------------------------------------------------------------\r\n" +
		"VideoLAN VLC VideoLAN.VLC 3.0.20     3.0.21   winget\r\n" +
		"Mozilla Firefox     Mozilla.Firefox    125.0                winget\r\n" +
		"Another VLC VideoLAN.VLC.Preview 4.0  4.1 winget\r\n"
	found := parseInventory(raw, map[string]bool{"videolan.vlc": true, "mozilla.firefox": true})
	if len(found) != 2 || found["videolan.vlc"].Available != "3.0.21" ||
		found["mozilla.firefox"].State != stateLatest {
		t.Fatalf("unexpected inventory: %#v", found)
	}
	search := searchFromOutput("Name Id Version\n-------------------\n7-Zip 7zip.7zip 24.05\nVLC media player VideoLAN.VLC 3.0.21")
	if len(search) != 2 || search[0].Package != "7zip.7zip" || search[1].Name != "VLC media player" {
		t.Fatalf("unexpected search: %#v", search)
	}
}

func TestComparisonAndPinnedVersion(t *testing.T) {
	for _, pair := range [][2]string{{"2.9", "2.10"}, {"1.2", "1.2.1"}, {"v1.0", "2.0"}} {
		if cmp, ok := compareVersions(pair[0], pair[1]); !ok || cmp >= 0 {
			t.Errorf("compareVersions(%q, %q) = %d, %v", pair[0], pair[1], cmp, ok)
		}
	}
	pinned := policyVersion(inventoryItem{Installed: "4.0", Available: "5.0", State: stateAvailable}, "3.0")
	if pinned.State != stateLocked || pinned.Available != "" {
		t.Fatalf("pinned item might downgrade: %#v", pinned)
	}
}

func TestLocalInstallerRoundTripWithSinglePortableFile(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "manager.exe")
	payload := filepath.Join(dir, "original.exe")
	target := filepath.Join(dir, "bundle.exe")
	data := []byte("a benign installer fixture")
	if err := os.WriteFile(stub, []byte("runner-stub"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payload, data, 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := hashFile(payload)
	if err != nil {
		t.Fatal(err)
	}
	a := app{ID: "u.fixture", Name: "Offline", Category: "Vlastní", Kind: localKind, Location: payload,
		Type: "exe", Args: []string{"/quiet"}, Hash: hash}
	p := bundle{Schema: format, Label: "Moje aplikace", Apps: []app{a}}
	log := func(string) {}
	verify := func(context.Context, string, string) error { return nil }
	if no, err := openBundle(stub); no != nil || err != nil {
		t.Fatalf("manager recognized as payload: %v, %v", no, err)
	}
	if err := pack(context.Background(), stub, target, p, false, verify, log, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(payload); err != nil {
		t.Fatal(err)
	}
	opened, err := openBundle(target)
	if err != nil || opened == nil {
		t.Fatalf("failed to open portable bundle: %v", err)
	}
	if len(opened.manifest.Apps) != 1 || opened.manifest.Arch != runtime.GOARCH {
		t.Fatalf("wrong manifest: %#v", opened.manifest)
	}
	item := opened.manifest.Apps[0]
	if !item.Embedded || item.Location != "" {
		t.Fatalf("source path leaked: %#v", item)
	}
	var out bytes.Buffer
	if err := copyLocalInstaller(&out, item, opened.payload); err != nil || !bytes.Equal(out.Bytes(), data) {
		t.Fatalf("installer extraction: %s %v", out.String(), err)
	}
	calls := 0
	env := environment{setup: func(ctx context.Context, a app, path string, background bool) (string, uint32, error) {
		calls++
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, data) || len(a.Args) != 1 || a.Args[0] != "/quiet" {
			t.Errorf("incorrect setup invocation: %q, %v, %v", b, a.Args, err)
		}
		return "", 3010, nil
	}}
	if r := runApps(context.Background(), env, opened.manifest.Apps, "", install, false, opened.payload, log, func(int, int) {}); r.done != 1 || r.reboot != 1 || calls != 1 {
		t.Fatalf("unexpected return codes: %#v, calls=%d", r, calls)
	}
	if err := opened.file.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(raw, data)
	if i < 0 {
		t.Fatal("installer bytes missing")
	}
	raw[i] ^= 0xFF
	if err := os.WriteFile(target, raw, 0600); err != nil {
		t.Fatal(err)
	}
	opened, err = openBundle(target)
	if err != nil || opened == nil {
		t.Fatalf("failed to open modified bundle: %v", err)
	}
	defer opened.file.Close()
	if err := copyLocalInstaller(io.Discard, opened.manifest.Apps[0], opened.payload); err == nil {
		t.Fatal("altered bytes passed verification")
	}
}

func TestFailedBundleLeavesExistingDestination(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "mgr.exe"), filepath.Join(dir, "out.exe")
	payload := filepath.Join(dir, "setup.exe")
	for _, path := range []string{src, dst, payload} {
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := bundle{Schema: format, Label: "Test", Apps: []app{{
		ID: "u.invalid", Name: "Broken", Category: "Test", Kind: localKind, Location: payload,
		Type: "exe", Args: []string{"/quiet"}, Hash: strings.Repeat("a", 64),
	}}}
	if err := pack(context.Background(), src, dst, p, false, nil, func(string) {}, nil); err == nil {
		t.Fatal("unexpected success for a changed installer")
	}
	out, err := os.ReadFile(dst)
	if err != nil || string(out) != "original" {
		t.Fatalf("destination changed: %q %v", out, err)
	}
}

func TestUpdateContinuesPastFailureAndSkipsMissingApps(t *testing.T) {
	makeApp := func(id string) app {
		return app{ID: "w." + id, Name: id, Category: "Test", Kind: wingetKind, Package: id}
	}
	fixtures := []app{makeApp("Fixture.First"), makeApp("Fixture.Missing"), makeApp("Fixture.Latest"), makeApp("Fixture.Last")}
	var actions []string
	env := environment{winget: func(ctx context.Context, args ...string) (string, uint32, error) {
		if args[0] == "list" {
			return "Name Id Version Available Source\n------------------------\n" +
				"First Fixture.First 1.0 2.0 winget\nLatest Fixture.Latest 2.0 winget\nLast Fixture.Last 1.0 2.0 winget", 0, nil
		}
		actions = append(actions, args[0]+" "+args[2])
		if args[2] == "Fixture.First" {
			return "", 0, errors.New("fixture failure")
		}
		if args[2] == "Fixture.Last" && strings.Contains(strings.Join(args, " "), "--locale cs-CZ") {
			return "", 0, nil
		}
		return "", 1, nil
	}}
	r := runApps(context.Background(), env, fixtures, "cs-CZ", update, true, nil, func(string) {}, func(int, int) {})
	if r.failed != 1 || r.done != 1 || r.skip != 2 ||
		strings.Join(actions, ",") != "upgrade Fixture.First,upgrade Fixture.Last" {
		t.Fatalf("wrong update queue: %#v; %v", r, actions)
	}
}
