package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func webFixturePE(inno, dll bool) []byte {
	p := minimalPE()
	flags := uint16(2)
	if dll {
		flags |= 0x2000
	}
	binary.LittleEndian.PutUint16(p[testPEStart+22:], flags)
	if inno {
		p = append(p, []byte("Inno Setup Setup Data (6.1.0)")...)
	}
	return p
}

func mockedResponse(mime string, body []byte, final string) *http.Response {
	u, _ := url.Parse(final)
	return &http.Response{
		Header: http.Header{"Content-Type": []string{mime}}, Body: io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)), Request: &http.Request{URL: u},
	}
}

func TestWebImportFollowsOneDownloadAnchor(t *testing.T) {
	const page = "https://example.org/thanks"
	const direct = "https://example.net/files/setup.exe?test=1"
	payload := webFixturePE(true, false)
	visited := []string{}
	get := func(ctx context.Context, address string) (*http.Response, error) {
		visited = append(visited, address)
		switch address {
		case page:
			b := []byte(`<!doctype html><script>var dummy='<a href="other.exe">';</script><a href="//example.net/files/setup.exe?test=1">Download</a>`)
			return mockedResponse("text/html; charset=utf-8", b, "https://example.org/page/thanks"), nil
		case direct:
			return mockedResponse("application/octet-stream", payload, "https://example.net/short-lived/setup.exe?token=changing"), nil
		}
		return nil, errors.New("unexpected address")
	}
	meta := func(ctx context.Context, path, kind string) (webMetadata, error) {
		actual, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(actual, payload) || kind != "exe" {
			t.Fatalf("metadata input invalid: type=%s error=%v", kind, err)
		}
		return webMetadata{Product: "Useful App", Publisher: "Useful Software", Version: "3.2.1",
			Thumbprint: strings.Repeat("A", 40)}, nil
	}
	found, err := inspectWebInstaller(context.Background(), page, get, meta)
	if err != nil || found.URL != direct || !found.Inno || !hashPattern.MatchString(found.Hash) || len(visited) != 2 {
		t.Fatalf("inspection = %#v, addresses = %v, error = %v", found, visited, err)
	}
	a := populateWebApp(app{ID: "u.WebFixture", Name: "Useful App", Kind: urlKind, WebSource: page}, found)
	if err := validateApp(a, false); err != nil || a.Interactive || a.Args[0] != "/VERYSILENT" || a.Version != "3.2.1" || a.Signer == "" {
		t.Fatalf("app = %#v, error = %v", a, err)
	}
}

func TestDirectEXEWithoutRecognizedSwitchesUsesWizard(t *testing.T) {
	const name = "https://example.org/download"
	get := func(ctx context.Context, address string) (*http.Response, error) {
		return mockedResponse("application/octet-stream", webFixturePE(false, false), address), nil
	}
	meta := func(ctx context.Context, path, kind string) (webMetadata, error) {
		return webMetadata{}, nil
	}
	found, err := inspectWebInstaller(context.Background(), name, get, meta)
	if err != nil {
		t.Fatal(err)
	}
	a := populateWebApp(app{ID: "u.WebFixture", Kind: urlKind, Name: "Wizard App", WebSource: name}, found)
	if err := validateApp(a, false); err != nil || !a.Interactive || len(a.Args) != 0 || a.Detect != a.Name {
		t.Fatalf("app = %#v, error = %v", a, err)
	}
}

func TestLandingRejectsAmbiguousAndInsecureLinks(t *testing.T) {
	base, _ := url.Parse("https://example.org/download/")
	for _, page := range []string{
		`<a href="x64.exe">x64</a><a href="arm.exe">ARM</a>`,
		`<a href="http://example.org/setup.exe">Insecure</a>`,
		`<script>var url='file.exe';</script>`,
	} {
		if got, err := landingInstaller(strings.NewReader(page), base); err == nil {
			t.Errorf("unexpectedly selected %q from %q", got, page)
		}
	}
	got, err := landingInstaller(strings.NewReader(`<a href="../one.exe?p=1&amp;r=2">One</a><a href="../one.exe?p=1&amp;r=2#fragment">Again</a>`), base)
	if err != nil || got != "https://example.org/one.exe?p=1&r=2" {
		t.Errorf("deduplicated redirect = %q, error = %v", got, err)
	}
}

func TestWebImportRejectsDLL(t *testing.T) {
	get := func(ctx context.Context, address string) (*http.Response, error) {
		return mockedResponse("application/octet-stream", webFixturePE(false, true), address), nil
	}
	meta := func(ctx context.Context, path, kind string) (webMetadata, error) {
		t.Error("DLL reached metadata reader")
		return webMetadata{}, nil
	}
	if _, err := inspectWebInstaller(context.Background(), "https://example.org/setup.exe", get, meta); err == nil {
		t.Fatal("DLL accepted as installer")
	}
}

func TestWebMSIUsesMetadataAndBuiltInArguments(t *testing.T) {
	payload := []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1, 1, 2}
	get := func(ctx context.Context, address string) (*http.Response, error) {
		return mockedResponse("application/octet-stream", payload, address), nil
	}
	meta := func(ctx context.Context, path, kind string) (webMetadata, error) {
		if kind != "msi" || filepath.Ext(path) != ".msi" {
			t.Fatalf("kind %q, path %q", kind, path)
		}
		return webMetadata{Product: "App for Windows", Version: "1.2.3"}, nil
	}
	address := "https://example.org/setup"
	found, err := inspectWebInstaller(context.Background(), address, get, meta)
	if err != nil {
		t.Fatal(err)
	}
	a := populateWebApp(app{ID: "u.WebFixture", Kind: urlKind, Name: "My App", WebSource: address}, found)
	if err := validateApp(a, false); err != nil || a.Type != "msi" || a.Interactive || a.Detect != "App for Windows" || len(a.Args) != 0 {
		t.Fatalf("MSI app = %#v, error = %v", a, err)
	}
}

func TestInteractiveSetupNeverRunsInBackground(t *testing.T) {
	a := app{ID: "u.WebFixture", Name: "Installer", Category: "Vlastní", Kind: urlKind, Type: "exe", Interactive: true,
		Detect: "Installer", Version: "2.0"}
	env := environment{local: func(context.Context) (map[string]string, error) {
		return map[string]string{"installer": "1.0"}, nil
	}, setup: func(context.Context, app, string, bool) (string, uint32, error) {
		t.Error("background setup unexpectedly ran")
		return "", 0, nil
	}}
	res := runApps(context.Background(), env, []app{a}, "", update, true, nil, func(string) {}, func(int, int) {})
	if res.done != 0 || res.skip != 1 || res.failed != 0 {
		t.Fatalf("background result = %+v", res)
	}
}

func TestWebImportOfficialEXEFixture(t *testing.T) {
	path := os.Getenv("KAMDAR_TEST_WEB_EXE")
	if path == "" {
		t.Skip("optional vendor EXE fixture")
	}
	if inno, err := inspectEXE(path); err != nil || !inno {
		t.Fatalf("vendor file: Inno=%v, error=%v", inno, err)
	}
}

func TestLatestReleaseSelectsNumericVersionAndSourceForgeDownload(t *testing.T) {
	antiDupl, _ := url.Parse("https://ermig1979.github.io/AntiDupl/english/download.html")
	html := `<a href="https://github.com/ermig1979/AntiDupl/releases/download/v2.3.8/AntiDupl.NET-2.3.8.exe">2.3.8</a>
	<a href="https://sourceforge.net/projects/antidupl/files/AntiDupl.NET-2.3.13.exe/download">2.3.13</a>
	<a href="https://github.com/ermig1979/AntiDupl/releases/download/v3.0.0-beta/AntiDupl.NET-3.0.0-beta.exe">Beta</a>
	<a href="https://github.com/ermig1979/AntiDupl/releases/download/v3.0.0/AntiDupl.NET-3.0.0.zip">Source</a>`
	address, err := selectLandingInstaller(strings.NewReader(html), antiDupl, true, "")
	want := "https://sourceforge.net/projects/antidupl/files/AntiDupl.NET-2.3.13.exe/download"
	if err != nil || address != want {
		t.Fatalf("selected %q, error %v", address, err)
	}
	sf, _ := url.Parse(address)
	mirror := "https://downloads.sourceforge.net/project/antidupl/AntiDupl.NET-2.3.13.exe?mirror=example"
	countdown := `<meta http-equiv="refresh" content="5; url=` + mirror + `"><a href="unrelated.exe">Other</a>`
	address, err = selectLandingInstaller(strings.NewReader(countdown), sf, true, "")
	if err != nil || address != mirror {
		t.Fatalf("countdown selected %q, error %v", address, err)
	}
	if cmp, ok := compareVersions("2.3.13", "2.3.13.0"); !ok || cmp != 0 {
		t.Fatalf("version comparison returned %d, %t", cmp, ok)
	}
}

func TestLatestReleaseRejectsUnrelatedVariants(t *testing.T) {
	base, _ := url.Parse("https://example.org/downloads/")
	markup := `<a href="edit-1.10.exe">Editor</a><a href="paint-2.5.exe">Paint</a>`
	if got, err := selectLandingInstaller(strings.NewReader(markup), base, true, ""); err == nil {
		t.Fatalf("selected ambiguous address %q", got)
	}
	if got, err := selectLandingInstaller(strings.NewReader(markup), base, true, "https://example.org/downloads/edit-1.9.exe"); err != nil || !strings.HasSuffix(got, "/edit-1.10.exe") {
		t.Fatalf("known installer family = %q, error = %v", got, err)
	}
}
