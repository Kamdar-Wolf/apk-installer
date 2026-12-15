package main

import (
	"errors"
	"io"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/net/html"
)

var (
	downloadVersion = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)+`)
	testRelease     = regexp.MustCompile(`(?i)(?:^|[./_ -])(?:pre-?release|beta|alpha|preview|nightly|snapshot|rc[0-9]*)(?:[./_ -]|$)`)
	downloadArch    = regexp.MustCompile(`(?i)(?:^|[-_. ])(x64|x86|amd64|arm64|aarch64|win64|win32|64bit|32bit)(?:[-_. ]|$)`)
)

type downloadLink struct {
	address, version, family, name string
	arch                           int
}

func parseDownload(u *url.URL) downloadLink {
	name := path.Base(strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/download"))
	link := downloadLink{address: u.String(), name: name, arch: 1}
	ext := strings.ToLower(path.Ext(name))
	if ext != ".exe" && ext != ".msi" {
		return link
	}
	stem := strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	if index := downloadVersion.FindStringIndex(stem); index != nil {
		link.version = stem[index[0]:index[1]]
		link.family = stem[:index[0]] + "{version}" + stem[index[1]:] + ext
		link.family = downloadArch.ReplaceAllString(link.family, "-{arch}-")
	}
	if architecture := downloadArch.FindStringSubmatch(stem); architecture != nil {
		switch architecture[1] {
		case "arm64", "aarch64":
			link.arch = 0
			if runtime.GOARCH == "arm64" {
				link.arch = 3
			}
		case "x64", "amd64", "win64", "64bit":
			link.arch = 2
			if runtime.GOARCH == "amd64" {
				link.arch = 3
			}
		default:
			link.arch = 1
		}
	}
	return link
}

func sourceForge(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return host == "sourceforge.net" || strings.HasSuffix(host, ".sourceforge.net")
}

func selectLandingInstaller(page io.Reader, base *url.URL, latest bool, previous string) (string, error) {
	limited := &io.LimitedReader{R: page, N: landingPageLimit + 1}
	z := html.NewTokenizer(limited)
	z.SetMaxBuf(landingPageLimit)
	links := map[string]downloadLink{}
	redirects := map[string]bool{}
	for {
		tokenType := z.Next()
		if tokenType == html.ErrorToken {
			if z.Err() != io.EOF || limited.N == 0 {
				return "", errors.New("stránku nelze zpracovat; použijte přímo odkaz na EXE nebo MSI")
			}
			break
		}
		if tokenType != html.StartTagToken && tokenType != html.SelfClosingTagToken {
			continue
		}
		token := z.Token()
		if token.Data != "a" && token.Data != "meta" {
			continue
		}
		attrs := make(map[string]string, len(token.Attr))
		for _, attr := range token.Attr {
			attrs[attr.Key] = strings.TrimSpace(attr.Val)
		}
		raw := attrs["href"]
		refresh := token.Data == "meta" && strings.EqualFold(attrs["http-equiv"], "refresh")
		if refresh {
			_, value, ok := strings.Cut(attrs["content"], ";")
			key, value, hasEquals := strings.Cut(value, "=")
			if !ok || !hasEquals || !strings.EqualFold(strings.TrimSpace(key), "url") {
				continue
			}
			raw = strings.Trim(strings.TrimSpace(value), "'\"")
		}
		if raw == "" {
			continue
		}
		href, err := base.Parse(raw)
		if err != nil {
			continue
		}
		href.Fragment = ""
		address := href.String()
		if !safeText(address, 8192) || !validHTTPS(address) || address == base.String() {
			continue
		}
		link := parseDownload(href)
		ext := strings.ToLower(path.Ext(link.name))
		file := ext == ".exe" || ext == ".msi"
		if latest && sourceForge(href) && strings.HasSuffix(href.Path, "/files/latest/download") {
			redirects[address] = true
		} else if refresh && (file || strings.EqualFold(href.Host, base.Host)) {
			redirects[address] = true
		} else if file && sourceForge(base) && sourceForge(href) &&
			(strings.EqualFold(attrs["id"], "direct-download-link") || strings.EqualFold(attrs["id"], "direct-download")) {
			redirects[address] = true
		} else if file && (latest || !strings.HasSuffix(href.Path, "/download")) &&
			(!latest || (link.arch > 0 && !testRelease.MatchString(href.Path))) {
			links[address] = link
		}
	}
	if len(redirects) == 1 {
		for address := range redirects {
			return address, nil
		}
	}
	if len(links) == 1 && len(redirects) == 0 {
		for address := range links {
			return address, nil
		}
	}
	if len(links) == 0 && len(redirects) == 0 {
		return "", errors.New("na stránce není přímý odkaz na EXE nebo MSI")
	}
	if latest && len(redirects) == 0 {
		prior := downloadLink{}
		if u, err := url.Parse(previous); err == nil {
			prior = parseDownload(u)
		}
		var best downloadLink
		var ambiguous bool
		for _, link := range links {
			if prior.family != "" && prior.family != link.family {
				continue
			}
			if link.version == "" || (best.family != "" && link.family != best.family) {
				return "", errMultipleDownloads
			}
			cmp, _ := compareVersions(best.version, link.version)
			switch {
			case best.address == "" || cmp < 0 || (cmp == 0 && link.arch > best.arch):
				best, ambiguous = link, false
			case cmp == 0 && link.arch == best.arch:
				ambiguous = true
			}
		}
		if best.address != "" && !ambiguous {
			return best.address, nil
		}
	}
	return "", errMultipleDownloads
}

var errMultipleDownloads = errors.New("na stránce je více instalátorů; zkopírujte přímý odkaz na požadovaný EXE nebo MSI")
