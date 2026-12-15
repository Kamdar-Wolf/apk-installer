package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const bundleMagic = "KAMDARPKG\x01"
const trailerSize = len(bundleMagic) + 8
const bundleLimit int64 = 20 << 30

type openedBundle struct {
	manifest bundle
	payload  *zip.Reader
	file     *os.File
}

var web = &http.Client{
	Timeout: 45 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 || !validHTTPS(req.URL.String()) {
			return errors.New("odmítnuté přesměrování stahování")
		}
		return nil
	},
}

func validHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" &&
		u.User == nil && u.Fragment == ""
}

func request(ctx context.Context, address string) (*http.Response, error) {
	if !validHTTPS(address) {
		return nil, errors.New("je vyžadováno HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Kamdar-Installer/1.4 (Windows; "+runtime.GOARCH+")")
	res, err := web.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("server vrátil HTTP %d (%s)", res.StatusCode, req.URL.Host)
	}
	return res, nil
}

func getRelease(ctx context.Context, address string) (release, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var r release
	res, err := request(ctx, address)
	if err != nil {
		return r, err
	}
	defer res.Body.Close()
	if err := readJSON(res.Body, &r, 16<<10); err != nil {
		return r, err
	}
	if !versionPattern.MatchString(r.Version) || len(r.Version) > 80 ||
		!validHTTPS(r.URL) || !hashPattern.MatchString(r.Hash) {
		return r, errors.New("zdroj verzí neobsahuje platná pole version, url a sha256")
	}
	return r, nil
}

func copyChecked(dst io.Writer, src io.Reader, expected string) (string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, installerLimit+1))
	hash := hex.EncodeToString(h.Sum(nil))
	if err != nil {
		return "", err
	}
	if n == 0 || n > installerLimit {
		return "", errors.New("instalátor je prázdný nebo přesahuje 4 GiB")
	}
	if expected != "" && !strings.EqualFold(hash, expected) {
		return "", fmt.Errorf("nesouhlasí SHA-256 (stažený soubor: %s)", hash)
	}
	return hash, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("vyberte běžný soubor")
	}
	return copyChecked(io.Discard, f, "")
}

func getInstaller(ctx context.Context, f *os.File, url, hash string) error {
	res, err := request(ctx, url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength > installerLimit {
		return errors.New("instalátor přesahuje 4 GiB")
	}
	_, err = copyChecked(f, res.Body, hash)
	return err
}

func entryName(a app) string { return "installers/" + a.ID + "." + a.Type }

func pack(ctx context.Context, exe, dst string, manifest bundle, freeze bool,
	verify func(context.Context, string, string) error, log func(string), sign func(context.Context, string) error, policies ...webPolicy) error {
	if len(manifest.Apps) == 0 {
		return errors.New("vyberte alespoň jednu aplikaci")
	}
	if err := validateSet(manifest.Apps, false); err != nil {
		return err
	}
	if strings.EqualFold(filepath.Clean(exe), filepath.Clean(dst)) {
		return errors.New("balíček musí mít jiné umístění než správce")
	}
	for _, a := range manifest.Apps {
		if (a.Kind == localKind && strings.EqualFold(filepath.Clean(a.Location), filepath.Clean(dst))) || extraDestinationConflicts(a, dst) || (a.Kind == portableKind && extraDestinationConflicts(portablePayload(a), dst)) {
			return fmt.Errorf("%s: výstup nesmí přepsat zdrojový instalátor", a.Name)
		}
	}
	src, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()
	manifest.Apps = append([]app(nil), manifest.Apps...)
	manifest.Arch, manifest.Schema = runtime.GOARCH, bundleFormat
	if info, err := os.Stat(dst); err == nil {
		origin, err := src.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(info, origin) {
			return errors.New("balíček musí mít jiné umístění než správce")
		}
	}
	var policy webPolicy
	if len(policies) > 0 {
		policy = policies[0]
	}
	return writeExecutable(dst, func(out *os.File) error {
		offset, err := copyBundleStub(out, src)
		if err != nil {
			return err
		}
		z := zip.NewWriter(out)
		extraCount := 0
		for i, item := range manifest.Apps {
			if err := ctx.Err(); err != nil {
				return err
			}
			if item.Kind == portableKind {
				log(tr(contextLanguage(ctx), "Přibaluji přenosnou složku: ") + item.Name)
				a, count, err := packPortable(ctx, z, item)
				if err != nil {
					return fmt.Errorf("%s: %w", item.Name, err)
				}
				extraCount += count
				item = a
			} else if item.Kind == localKind || (freeze && item.Kind != wingetKind) {
				log(tr(contextLanguage(ctx), "Vkládám do balíčku: ") + item.Name)
				a, err := packInstaller(ctx, z, item, verify, policy)
				if err != nil {
					return fmt.Errorf("%s: %w", item.Name, err)
				}
				item = a
			}
			if len(item.Extras) != 0 {
				log(tr(contextLanguage(ctx), "Přibaluji vlastní soubory: ") + item.Name)
				a, count, err := packExtras(ctx, z, item)
				if err != nil {
					return fmt.Errorf("%s: %w", item.Name, err)
				}
				extraCount += count
				item = a
			}
			if extraCount > extraCountLimit {
				return errors.New("příliš mnoho položek uvnitř příloh")
			}
			manifest.Apps[i] = item
		}
		manifestEntry, err := z.Create("manifest.json")
		if err != nil {
			return err
		}
		if err := writeManifest(manifestEntry, manifest); err != nil {
			return err
		}
		if err := z.Close(); err != nil {
			return err
		}
		end, err := out.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		if end-offset > bundleLimit {
			return errors.New("balíček přesahuje 20 GiB")
		}
		var trailer [trailerSize]byte
		copy(trailer[:], bundleMagic)
		binary.LittleEndian.PutUint64(trailer[len(bundleMagic):], uint64(offset))
		_, err = out.Write(trailer[:])
		return err
	}, func(path string) error {
		if sign != nil {
			log(tr(contextLanguage(ctx), "Podepisuji hotový balíček…"))
			if err := sign(ctx, path); err != nil {
				return err
			}
			log(tr(contextLanguage(ctx), "Podpis balíčku byl ověřen."))
		}
		opened, err := openBundle(path)
		if err != nil {
			return err
		}
		if opened == nil {
			return errors.New("v dokončeném EXE chybí instalační data")
		}
		return opened.file.Close()
	})
}

func writeExecutable(path string, write func(*os.File) error, finalize func(string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".kamdar-build-*.exe")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := finalize(name); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func packInstaller(ctx context.Context, z *zip.Writer, a app,
	verify func(context.Context, string, string) error, policy webPolicy) (app, error) {
	path := a.Location
	if a.Kind != localKind {
		dir, err := os.MkdirTemp("", "Kamdar-Installer-*")
		if err != nil {
			return a, err
		}
		defer os.RemoveAll(dir)
		if a.Latest {
			a, path, err = policy.stage(ctx, a, dir)
			if err != nil {
				return a, err
			}
		} else {
			address := a.Location
			if a.Kind == feedKind {
				r, err := getRelease(ctx, address)
				if err != nil {
					return a, err
				}
				a.Version, address, a.Hash = r.Version, r.URL, r.Hash
			}
			path = filepath.Join(dir, "setup."+a.Type)
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return a, err
			}
			err = getInstaller(ctx, f, address, a.Hash)
			closeErr := f.Close()
			if err != nil {
				return a, err
			}
			if closeErr != nil {
				return a, closeErr
			}
		}

		if a.Signer != "" {
			if err := verify(ctx, path, a.Signer); err != nil {
				return a, err
			}
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return a, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return a, errors.New("instalátor musí být běžný soubor")
	}
	a.Kind, a.Location, a.WebSource, a.Embedded, a.Latest = localKind, "", "", true, false
	w, err := z.CreateHeader(&zip.FileHeader{Name: entryName(a), Method: zip.Store})
	if err != nil {
		return a, err
	}
	_, err = copyChecked(w, f, a.Hash)
	return a, err
}

func openBundle(exe string) (*openedBundle, error) {
	f, err := os.Open(exe)
	if err != nil {
		return nil, err
	}
	b, err := openFromFile(f)
	if err != nil || b == nil {
		f.Close()
	}
	return b, err
}

func openFromFile(f *os.File) (*openedBundle, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	offset, footer, err := bundleFooter(f, st.Size())
	if err != nil {
		return nil, err
	}
	if footer == 0 {
		return nil, nil
	}
	size := footer - offset
	if offset < 1 || size <= 0 || size > bundleLimit {
		return nil, errors.New("balíček má poškozenou hlavičku")
	}
	z, err := zip.NewReader(io.NewSectionReader(f, offset, size), size)
	if err != nil {
		return nil, err
	}
	m, err := z.Open("manifest.json")
	if err != nil {
		return nil, err
	}
	defer m.Close()
	var p bundle
	if err := readJSON(m, &p, packageMetadataLimit); err != nil {
		return nil, err
	}
	if (p.Schema != format && p.Schema != bundleFormat) || !validLanguage(p.Language) || p.Arch != runtime.GOARCH || len(p.Apps) == 0 ||
		!safeText(p.Label, 256) || (p.Locale != "" && !localePattern.MatchString(p.Locale)) {
		return nil, errors.New("neplatný formát instalačního balíčku")
	}
	if err := validateSet(p.Apps, true); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, entry := range z.File {
		if seen[entry.Name] {
			return nil, errors.New("balíček obsahuje duplicitní soubor")
		}
		seen[entry.Name] = true
	}
	count, extraCount := 1, 0
	for _, a := range p.Apps {
		if a.Kind == localKind {
			if !a.Embedded || !seen[entryName(a)] {
				return nil, fmt.Errorf("%s: v balíčku chybí instalátor", a.Name)
			}
			count++
		}
		sources := []app{a}
		if a.Portable != nil {
			sources = append(sources, portablePayload(a))
		}
		for _, source := range sources {
			for i, x := range source.Extras {
				extraCount += len(x.Entries)
				if p.Schema != bundleFormat || extraCount > extraCountLimit {
					return nil, errors.New("neplatná vložená příloha")
				}
				for j, item := range x.Entries {
					if item.Dir {
						continue
					}
					if !seen[extraEntryName(source, i, j)] {
						return nil, fmt.Errorf("%s: v balíčku chybí příloha", a.Name)
					}
					count++
				}
			}
		}
	}

	if count != len(z.File) {
		return nil, errors.New("balíček obsahuje neočekávané soubory")
	}
	return &openedBundle{manifest: p, payload: z, file: f}, nil
}
