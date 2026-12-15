package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const landingPageLimit = 2 << 20

type webMetadata struct {
	Product, Version, Publisher, Thumbprint string
}

type webInspection struct {
	URL, Hash, Kind string
	LinkVersion     string
	Metadata        webMetadata
	Inno            bool
}

type installerRequest func(context.Context, string) (*http.Response, error)
type installerMetadata func(context.Context, string, string) (webMetadata, error)

func inspectWebInstaller(ctx context.Context, address string, get installerRequest, metadata installerMetadata) (webInspection, error) {
	dir, err := os.MkdirTemp("", "Kamdar-Web-*")
	if err != nil {
		return webInspection{}, err
	}
	defer os.RemoveAll(dir)
	found, _, err := stageWebInstaller(ctx, address, dir, get, metadata, false, "")
	return found, err
}

func openWebInstaller(ctx context.Context, address string, get installerRequest, latest bool, reference string) (webInspection, *http.Response, *bufio.Reader, error) {
	visited := map[string]bool{}
	for len(visited) < 8 && !visited[address] {
		if !safeText(address, 8192) || !validHTTPS(address) {
			return webInspection{}, nil, nil, errors.New("zadejte platnou adresu HTTPS")
		}
		visited[address] = true
		res, err := get(ctx, address)
		if err != nil {
			return webInspection{}, nil, nil, err
		}
		base, _ := url.Parse(address)
		if res.Request != nil && res.Request.URL != nil {
			base = res.Request.URL
		}
		body := bufio.NewReader(res.Body)
		head, _ := body.Peek(8)
		var kind string
		switch {
		case bytes.HasPrefix(head, []byte("MZ")):
			kind = "exe"
		case bytes.Equal(head, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}):
			kind = "msi"
		}
		if kind != "" {
			original, _ := url.Parse(address)
			version := parseDownload(original).version
			if version == "" {
				version = parseDownload(base).version
			}
			if version == "" {
				_, parameters, _ := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
				version = parseDownload(&url.URL{Path: parameters["filename"]}).version
			}
			return webInspection{URL: address, Kind: kind, LinkVersion: version}, res, body, nil
		}
		sample, _ := body.Peek(512)
		if !strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html") &&
			!strings.HasPrefix(http.DetectContentType(sample), "text/html") {
			res.Body.Close()
			return webInspection{}, nil, nil, errors.New("odkaz nevrátil instalační soubor EXE ani MSI")
		}
		next, err := selectLandingInstaller(body, base, latest, reference)
		res.Body.Close()
		if err != nil {
			return webInspection{}, nil, nil, err
		}
		address = next
	}
	return webInspection{}, nil, nil, errors.New("stránka nevede přímo k instalátoru; použijte odkaz na EXE nebo MSI")
}

func stageWebInstaller(ctx context.Context, address, dir string, get installerRequest, metadata installerMetadata, latest bool, reference string) (webInspection, string, error) {
	found, res, body, err := openWebInstaller(ctx, address, get, latest, reference)
	if err != nil {
		return found, "", err
	}
	defer res.Body.Close()
	path := filepath.Join(dir, "setup."+found.Kind)
	found.Hash, err = saveInspectedInstaller(path, contextReader{ctx, body}, res.ContentLength)
	if err != nil {
		return found, "", err
	}
	if found.Kind == "exe" {
		found.Inno, err = inspectEXE(path)
		if err != nil {
			return found, "", err
		}
	}
	found.Metadata, err = metadata(ctx, path, found.Kind)
	return found, path, err
}

func landingInstaller(page io.Reader, base *url.URL) (string, error) {
	return selectLandingInstaller(page, base, false, "")
}

type webPolicy struct {
	metadata installerMetadata
	approve  func(context.Context, app, webInspection) bool
}

func (policy webPolicy) stage(ctx context.Context, a app, dir string) (app, string, error) {
	if policy.metadata == nil {
		return a, "", errors.New("nelze ověřit aktuální webový instalátor")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	found, path, err := stageWebInstaller(ctx, a.WebSource, dir, request, policy.metadata, true, a.Location)
	if err != nil {
		return a, "", err
	}
	if a.Type != found.Kind {
		return a, "", errors.New("web změnil formát instalátoru; znovu načtěte údaje v katalogu")
	}
	if a.Signer != "" && !strings.EqualFold(a.Signer, found.Metadata.Thumbprint) {
		return a, "", errors.New("podpis nebo otisk certifikátu instalátoru nesouhlasí")
	}
	version := found.LinkVersion
	if version == "" {
		version = found.Metadata.Version
	}
	// A resolved page can change between the inventory check and download.
	if cmp, ok := compareVersions(a.Version, version); ok && cmp > 0 {
		return a, "", errors.New("webový zdroj vrátil starší verzi; ověřte odkaz v katalogu")
	}
	if !strings.EqualFold(a.Hash, found.Hash) && a.Signer == "" &&
		(policy.approve == nil || !policy.approve(ctx, a, found)) {
		return a, "", errors.New("novou verzi webového instalátoru bez ověřeného vydavatele je potřeba potvrdit při ručním spuštění")
	}
	a.Location, a.Hash, a.Version = found.URL, found.Hash, version
	if a.AutoInno && !found.Inno {
		return a, "", errors.New("změnil se typ instalačního průvodce; znovu načtěte údaje v katalogu")
	}
	return a, path, nil
}

func liveVersion(ctx context.Context, a app) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	found, response, _, err := openWebInstaller(ctx, a.WebSource, request, true, a.Location)
	if err != nil {
		return "", err
	}
	response.Body.Close()
	return found.LinkVersion, nil
}

func saveInspectedInstaller(path string, r io.Reader, size int64) (string, error) {
	if size > installerLimit {
		return "", errors.New("instalátor přesahuje 4 GiB")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	hash, err := copyChecked(f, r, "")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return hash, err
}

func inspectEXE(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	layout, err := readPE(f, st.Size())
	if err != nil {
		return false, err
	}
	var flags [2]byte
	if layout.checksum < 66 {
		return false, errors.New("odkaz nevrátil spustitelný soubor EXE")
	}
	if _, err := f.ReadAt(flags[:], layout.checksum-66); err != nil {
		return false, err
	}
	characteristics := binary.LittleEndian.Uint16(flags[:])
	if characteristics&2 == 0 || characteristics&0x2000 != 0 {
		return false, errors.New("odkaz nevrátil spustitelný soubor EXE")
	}
	b := make([]byte, min(st.Size(), 8<<20))
	if _, err := f.ReadAt(b, 0); err != nil {
		return false, err
	}
	return bytes.Contains(b, []byte("Inno Setup Setup Data (")), nil
}

func populateWebApp(a app, found webInspection) app {
	a.Location, a.Hash, a.Type = found.URL, found.Hash, found.Kind
	a.Publisher = found.Metadata.Publisher
	a.Signer = found.Metadata.Thumbprint
	a.Detect = a.Name
	product := found.Metadata.Product
	lower := strings.ToLower(product)
	if product != "" && (a.Type == "msi" || (!strings.Contains(lower, "installer") && !strings.Contains(lower, "setup"))) {
		a.Detect = product
	}
	a.Version = found.Metadata.Version
	if a.Latest && found.LinkVersion != "" {
		a.Version = found.LinkVersion
	}
	a.Interactive = a.Type == "exe" && !found.Inno
	a.Args = nil
	a.AutoInno = found.Inno
	if found.Inno {
		a.Args = []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/SP-", "/NORESTART", "/RESTARTEXITCODE=3010"}
	}
	if a.Category == "" {
		a.Category = "Vlastní"
	}
	return a
}

func webMetadataField(s string, maxLength int) string {
	s = strings.Join(strings.Fields(s), " ")
	if !safeText(s, maxLength) {
		return ""
	}
	return s
}

func normalizeWebVersion(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		return ""
	}
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	s = strings.TrimLeft(strings.Join(parts, "."), "vV")
	if versionPattern.MatchString(s) {
		return s
	}
	return ""
}

func webMetadataLine(lang string, a app) string {
	mode := tr(lang, "Tichá instalace")
	if a.Interactive {
		mode = tr(lang, "Instalační průvodce")
	}
	line := fmt.Sprintf("%s · %s", strings.ToUpper(a.Type), mode)
	if a.Version != "" {
		line += " · " + a.Version
	}
	if a.Publisher != "" {
		line += " · " + a.Publisher
	}
	return line
}
