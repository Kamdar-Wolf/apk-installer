package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const format = 1
const bundleFormat = 2
const catalogRevision = 2

const (
	wingetKind   = "winget"
	urlKind      = "https"
	localKind    = "local"
	feedKind     = "feed"
	portableKind = "portable"
)

const metadataLimit = 16 << 20
const installerLimit = 4 << 30

type app struct {
	retryExtrasOnly bool
	ManualSetup     bool         `json:"-"`
	InstallPath     string       `json:"-"`
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	Category        string       `json:"category"`
	Description     string       `json:"description,omitempty"`
	DescriptionEN   string       `json:"descriptionEN,omitempty"`
	Root            string       `json:"applicationRoot,omitempty"`
	RegistryName    string       `json:"rootRegistryName,omitempty"`
	Portable        *portableApp `json:"portable,omitempty"`
	Extras          []extra      `json:"extraFiles,omitempty"`
	Kind            string       `json:"kind"`
	Package         string       `json:"package,omitempty"`
	Location        string       `json:"location,omitempty"`
	Latest          bool         `json:"latestFromWeb,omitempty"`
	AutoInno        bool         `json:"innoSetupDetected,omitempty"`
	WebSource       string       `json:"webSource,omitempty"`
	Publisher       string       `json:"publisher,omitempty"`
	Interactive     bool         `json:"interactive,omitempty"`
	Type            string       `json:"installerType,omitempty"`
	Args            []string     `json:"arguments,omitempty"`
	Hash            string       `json:"sha256,omitempty"`
	Signer          string       `json:"certificateThumbprint,omitempty"`
	Detect          string       `json:"displayName,omitempty"`
	Version         string       `json:"version,omitempty"`
	Track           bool         `json:"trackUpdates"`
	Embedded        bool         `json:"embedded,omitempty"`
}

type config struct {
	Schema   int              `json:"schema"`
	Apps     []app            `json:"apps"`
	Selected []string         `json:"selected"`
	Locale   string           `json:"locale,omitempty"`
	Schedule string           `json:"schedule,omitempty"`
	Language string           `json:"interfaceLanguage,omitempty"`
	Revision int              `json:"catalogRevision,omitempty"`
	Signing  *signingSettings `json:"bundleSigning,omitempty"`
	Presets  []installPreset  `json:"installPresets,omitempty"`
}

type profile struct {
	Schema   int      `json:"schema"`
	Apps     []app    `json:"apps"`
	Selected []string `json:"selected"`
	Locale   string   `json:"locale,omitempty"`
	Revision int      `json:"catalogRevision,omitempty"`
}

type bundle struct {
	Schema   int    `json:"schema"`
	Apps     []app  `json:"apps"`
	Locale   string `json:"locale,omitempty"`
	Label    string `json:"label"`
	Language string `json:"interfaceLanguage,omitempty"`
	Arch     string `json:"architecture"`
}

type release struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	Hash    string `json:"sha256"`
}

type inventoryItem struct {
	Installed string `json:"installed,omitempty"`
	Available string `json:"available,omitempty"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
}

type report struct {
	Computer string                   `json:"computer,omitempty"`
	At       string                   `json:"at"`
	Items    map[string]inventoryItem `json:"items"`
	Error    string                   `json:"error,omitempty"`
}

var (
	idPattern      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+-]{1,159}$`)
	localePattern  = regexp.MustCompile(`^[a-zA-Z]{2,8}(-[a-zA-Z0-9]{2,8}){0,4}$`)
	hashPattern    = regexp.MustCompile(`(?i)^[a-f0-9]{64}$`)
	signerPattern  = regexp.MustCompile(`(?i)^[a-f0-9]{40}$`)
	versionPattern = regexp.MustCompile(`^[0-9]+([._,-][0-9]+)*$`)
)

//go:embed catalog.tsv
var seed string

func defaultCatalog() []app {
	var apps []app
	for _, line := range strings.Split(strings.TrimSpace(seed), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		apps = append(apps, app{
			ID: "w." + fields[2], Name: fields[1], Category: fields[0],
			Kind: wingetKind, Package: fields[2], Track: true, Description: fields[3], DescriptionEN: fields[4],
		})
	}
	return apps
}

func enrichCatalog(apps []app, revision int) {
	known := make(map[string][6]string)
	for _, line := range strings.Split(strings.TrimSpace(seed), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		known[strings.ToLower(fields[2])] = [6]string(fields)
	}
	for i := range apps {
		a := &apps[i]
		builtin := known[strings.ToLower(a.Package)]
		if builtin[0] != "" {
			if a.Category == "" || (revision < catalogRevision && a.Category == builtin[5]) {
				a.Category = builtin[0]
			}
			if a.Description == "" {
				a.Description = builtin[3]
			}
			if a.DescriptionEN == "" {
				a.DescriptionEN = builtin[4]
			}
		} else if a.Category == "" {
			a.Category = "Vlastní"
		}
	}
}

func (a app) summary(lang string) string {
	if lang == "en" && a.DescriptionEN != "" {
		return a.DescriptionEN
	}
	if a.Description != "" {
		return a.Description
	}
	if a.DescriptionEN != "" {
		return a.DescriptionEN
	}
	switch a.Kind {
	case wingetKind:
		return tr(lang, "Instalace z katalogu WinGet (%s).", a.Package)
	case portableKind:
		return tr(lang, "Přenosná aplikace kopírovaná ze složky.")
	case localKind:
		return tr(lang, "Vlastní místní instalátor ve formátu %s.", strings.ToUpper(a.Type))
	case urlKind:
		return tr(lang, "Přímé stažení instalátoru %s přes HTTPS.", strings.ToUpper(a.Type))
	default:
		return tr(lang, "Instalátor %s s automatickým zjišťováním verze.", strings.ToUpper(a.Type))
	}
}

func validLanguage(lang string) bool { return lang == "" || lang == "cs" || lang == "en" }

func newID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "u." + hex.EncodeToString(b[:]), nil
}

func safeText(s string, max int) bool {
	return len(s) <= max && !strings.ContainsAny(s, "\x00\r\n")
}

func validateApp(a app, packed bool) error {
	fail := func(s string) error { return fmt.Errorf("%s: %s", a.Name, s) }
	if !idPattern.MatchString(a.ID) || strings.TrimSpace(a.Name) == "" || !safeText(a.Name, 256) ||
		strings.TrimSpace(a.Category) == "" || !safeText(a.Category, 128) || !safeText(a.Detect, 256) ||
		!safeText(a.Version, 128) || strings.ContainsAny(a.Version, " \t") {
		return fail("doplňte platný název, kategorii a případně verzi bez mezer")
	}
	if !safeText(a.Description, 420) || !safeText(a.DescriptionEN, 420) {
		return fail("popis musí být na jednom řádku a do 420 bajtů")
	}
	if err := validateExtras(a, packed); err != nil {
		return fail(err.Error())
	}
	if a.Kind == portableKind {
		if err := validatePortable(a, packed); err != nil {
			return fail(err.Error())
		}
		return nil
	}
	if a.Portable != nil {
		return fail("neplatná konfigurace přenosné složky")
	}
	if a.Latest && (a.Kind != urlKind || a.WebSource == "") {
		return fail("pro aktuální verzi zadejte adresu stránky HTTPS")
	}
	if a.WebSource != "" && (a.Kind != urlKind || !safeText(a.WebSource, 8192) || !validHTTPS(a.WebSource)) {
		return fail("zadejte platnou adresu HTTPS")
	}
	if !safeText(a.Publisher, 256) {
		return fail("neplatný název vydavatele")
	}
	if a.Interactive && (a.Type != "exe" || (a.Kind != urlKind && a.Kind != localKind)) {
		return fail("instalační průvodce je dostupný jen pro vlastní soubory EXE")
	}
	if a.Embedded && (!packed || a.Kind != localKind || a.Location != "") {
		return fail("neplatná vložená položka")
	}
	if a.Kind == wingetKind {
		if !idPattern.MatchString(a.Package) || !strings.Contains(a.Package, ".") ||
			a.Location != "" || a.Type != "" || a.Hash != "" || a.Signer != "" || a.Detect != "" || len(a.Args) != 0 {
			return fail("zadejte přesné ID balíčku WinGet, například VideoLAN.VLC")
		}
		return nil
	}
	if a.Package != "" || (a.Type != "msi" && a.Type != "exe") {
		return fail("zvolte typ EXE nebo MSI")
	}
	if len(a.Args) > 40 || (a.Type == "exe" && len(a.Args) == 0 && !a.Interactive) {
		return fail("EXE vyžaduje argumenty pro tichou instalaci")
	}
	for _, v := range a.Args {
		if !safeText(v, 1200) {
			return fail("neplatný argument instalátoru")
		}
		if a.Type == "msi" {
			key, _, ok := strings.Cut(v, "=")
			if !ok || !regexpMSIKey.MatchString(key) || key == "REBOOT" || key == "REBOOTPROMPT" {
				return fail("MSI přijímá pouze vlastnosti ve tvaru KLÍČ=hodnota bez nastavení restartu")
			}
		}
	}
	if a.Signer != "" && !signerPattern.MatchString(a.Signer) {
		return fail("otisk certifikátu musí mít 40 hexadecimálních znaků")
	}
	switch a.Kind {
	case localKind:
		if !a.Embedded && (!filepath.IsAbs(a.Location) || !safeText(a.Location, 4096) ||
			!strings.EqualFold(filepath.Ext(a.Location), "."+a.Type)) {
			return fail("vyberte místní soubor odpovídajícího typu")
		}
	case urlKind, feedKind:
		if !safeText(a.Location, 8192) || !validHTTPS(a.Location) {
			return fail("zadejte platnou adresu HTTPS")
		}
	default:
		return fail("neznámý typ zdroje")
	}
	if a.Kind == feedKind {
		if a.Signer == "" || a.Detect == "" || a.Hash != "" {
			return fail("zdroj verzí vyžaduje otisk certifikátu a název aplikace z Windows")
		}
	} else if !hashPattern.MatchString(a.Hash) {
		return fail("zadejte SHA-256 o délce 64 hexadecimálních znaků")
	}
	return nil
}

var regexpMSIKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,80}$`)

func validateSet(apps []app, packed bool) error {
	if len(apps) > 1000 {
		return errors.New("příliš mnoho položek (limit 1 000)")
	}
	ids, packages := map[string]bool{}, map[string]bool{}
	for _, a := range apps {
		if err := validateApp(a, packed); err != nil {
			return err
		}
		pkg := strings.ToLower(a.Package)
		if ids[a.ID] || (pkg != "" && packages[pkg]) {
			return fmt.Errorf("duplicitní položka: %s", a.Name)
		}
		ids[a.ID], packages[pkg] = true, true
	}
	return nil
}

func validateProfile(p profile) error {
	if p.Schema != format || (p.Locale != "" && !localePattern.MatchString(p.Locale)) {
		return errors.New("nepodporovaný formát profilu nebo kód jazyka")
	}
	if err := validateSet(p.Apps, false); err != nil {
		return err
	}
	if len(p.Selected) != len(selectedApps(p.Apps, p.Selected)) {
		return errors.New("výběr obsahuje neznámou nebo duplicitní položku")
	}
	return nil
}

func selectedApps(apps []app, ids []string) []app {
	var result []app
	for _, a := range apps {
		if slices.Contains(ids, a.ID) {
			result = append(result, a)
		}
	}
	return result
}

func readJSON(r io.Reader, dst any, limit int) error {
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return err
	}
	if len(b) > limit {
		return errors.New("soubor překračuje maximální velikost")
	}
	return json.Unmarshal(b, dst)
}

func loadJSON(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return readJSON(f, dst, metadataLimit)
}

func atomicWrite(path string, write func(*os.File) error) error {
	return writeAtomic(path, true, write)
}

func writeAtomic(path string, overwrite bool, write func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".kamdar-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !overwrite {
		return publishExclusive(f.Name(), path)
	}
	return os.Rename(f.Name(), path)
}

func writeJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > metadataLimit-1 {
		return errors.New("soubor překračuje maximální velikost")
	}
	return atomicWrite(path, func(f *os.File) error {
		_, err := f.Write(append(b, '\n'))
		return err
	})
}

func readConfig(dir string) (config, error) {
	c := config{}
	err := loadJSON(filepath.Join(dir, "katalog.json"), &c)
	if errors.Is(err, os.ErrNotExist) {
		c = config{Schema: format, Apps: defaultCatalog(), Revision: catalogRevision}
		return c, validateSet(c.Apps, false)
	}
	if err != nil {
		return config{}, err
	}
	if c.Signing != nil {
		if err := c.Signing.validate(); err != nil {
			return config{}, err
		}
	}
	if !validLanguage(c.Language) {
		return config{}, errors.New("neplatný jazyk rozhraní")
	}
	c.Apps, err = catalogSources(dir, c.Apps)
	if err != nil {
		return config{}, err
	}
	enrichCatalog(c.Apps, c.Revision)
	c.Revision = catalogRevision
	if c.Schedule != "" && c.Schedule != "check" && c.Schedule != "update" {
		return config{}, errors.New("neplatný režim plánování")
	}
	return c, validateProfile(profile{Schema: c.Schema, Apps: c.Apps, Selected: c.Selected, Locale: c.Locale, Revision: c.Revision})
}

func writeManifest(w io.Writer, p bundle) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(b) > packageMetadataLimit {
		return errors.New("seznam položek balíčku je příliš velký")
	}
	_, err = w.Write(b)
	return err
}
