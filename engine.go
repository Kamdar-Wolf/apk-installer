package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	stateMissing   = "Nenainstalováno"
	stateLatest    = "Aktuální"
	stateAvailable = "K aktualizaci"
	stateInstalled = "Nainstalováno"
	stateLocked    = "Připnutá verze"
	stateUnknown   = "Neověřeno"
)

type environment struct {
	web      webPolicy
	winget   func(context.Context, ...string) (string, uint32, error)
	local    func(context.Context) (map[string]string, error)
	verify   func(context.Context, string, string) error
	setup    func(context.Context, app, string, bool) (string, uint32, error)
	root     func(context.Context, app) (string, error)
	shortcut func(context.Context, app, string) error
}

type operation int

const (
	install operation = iota
	update
	remove
)

type result struct {
	done, skip, failed, reboot int
	failedApps                 []app
}

func (r *result) recordFailure(a app) {
	r.failed++
	r.failedApps = append(r.failedApps, a)
}

func (r result) summary(lang string) string {
	return tr(lang, "Hotovo: %d    Přeskočeno: %d    Chyby: %d    Vyžaduje restart: %d", r.done, r.skip, r.failed, r.reboot)
}

var listGap = regexp.MustCompile(`[ \t]{2,}`)
var escapeSequence = regexp.MustCompile("\\x1b\\[[0-?]*[ -/]*[@-~]")

func cleanOutput(raw string) string {
	s := escapeSequence.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func tableRows(raw string) []string {
	var rows []string
	started := false
	for _, line := range strings.Split(cleanOutput(raw), "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= 5 && strings.Trim(line, "-") == "" {
			started = true
			continue
		}
		if started && line != "" {
			rows = append(rows, line)
		}
	}
	return rows
}

func parseInventory(raw string, wanted map[string]bool) map[string]inventoryItem {
	result := map[string]inventoryItem{}
	for _, line := range tableRows(raw) {
		columns := strings.Fields(line)
		for index := len(columns) - 2; index > 0; index-- {
			id := strings.ToLower(columns[index])
			if !wanted[id] {
				continue
			}
			fields := columns[index+1:]
			if fields[len(fields)-1] == "winget" {
				fields = fields[:len(fields)-1]
			}
			if len(fields) == 0 {
				break
			}
			current := fields[0]
			fields = fields[1:]
			if (current == "<" || current == ">") && len(fields) > 0 {
				current += " " + fields[0]
				fields = fields[1:]
			}
			item := inventoryItem{Installed: current, State: stateLatest}
			if len(fields) > 0 {
				item.Available, item.State = strings.Join(fields, " "), stateAvailable
			}
			previous := result[id]
			if previous.Installed == "" || item.Available != "" {
				result[id] = item
			}
			break
		}
	}
	return result
}

var searchID = regexp.MustCompile(`^[A-Za-z0-9_+-]*[A-Za-z][A-Za-z0-9_+-]*(\.[A-Za-z0-9_+-]+)+$`)

func searchFromOutput(raw string) []app {
	var results []app
	for _, line := range tableRows(raw) {
		fields := strings.Fields(line)
		for i := 1; i+1 < len(fields); i++ {
			// A WinGet search result has a package identifier before its version.
			// Prefer a field whose preceding boundary is padded by the formatter.
			id := fields[i]
			if !searchID.MatchString(id) || strings.Contains(fields[i+1], "…") {
				continue
			}
			parts := listGap.Split(line, -1)
			if i+2 < len(fields) && searchID.MatchString(fields[i+1]) && len(parts) >= 2 &&
				!strings.HasPrefix(parts[1], id+" ") && parts[1] != id {
				continue
			}
			results = append(results, app{
				ID: "w." + id, Name: strings.Join(fields[:i], " "), Category: "Vlastní",
				Kind: wingetKind, Package: id, Track: true,
			})
			break
		}
	}
	return results
}

func policyVersion(item inventoryItem, target string) inventoryItem {
	if target == "" || item.Installed == "" {
		return item
	}
	item.Available = ""
	if cmp, ok := compareVersions(item.Installed, target); ok && cmp < 0 {
		item.State, item.Available = stateAvailable, target
	} else {
		item.State = stateLocked
	}
	return item
}

func compareVersions(current, target string) (int, bool) {
	current, target = strings.TrimSpace(current), strings.TrimSpace(target)
	if current == "" || target == "" {
		return 0, false
	}
	if strings.EqualFold(current, target) {
		return 0, true
	}
	current = strings.TrimLeft(current, "vV")
	target = strings.TrimLeft(target, "vV")
	if !versionPattern.MatchString(current) || !versionPattern.MatchString(target) {
		return 0, false
	}
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("._,-", r) })
	}
	a, b := split(current), split(target)
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := "", ""
		if i < len(a) {
			x = strings.TrimLeft(a[i], "0")
		}
		if i < len(b) {
			y = strings.TrimLeft(b[i], "0")
		}
		if len(x) != len(y) {
			return len(x) - len(y), true
		}
		if cmp := strings.Compare(x, y); cmp != 0 {
			return cmp, true
		}
	}
	return 0, true
}

func computerKey() string {
	name, _ := os.Hostname()
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return fmt.Sprintf("%x", sum[:12])
}

func inspect(ctx context.Context, env environment, apps []app, log func(string)) report {
	r := report{Computer: computerKey(), At: time.Now().Format(time.RFC3339), Items: map[string]inventoryItem{}}
	wanted := map[string]bool{}
	hasCustom := false
	for _, a := range apps {
		if a.Kind == wingetKind {
			wanted[strings.ToLower(a.Package)] = true
		} else if a.Detect != "" {
			hasCustom = true
		}
	}
	var wingetItems map[string]inventoryItem
	var wingetErr, localErr error
	if len(wanted) > 0 {
		out, code, err := env.winget(ctx, "list", "--source", "winget", "--accept-source-agreements", "--disable-interactivity")
		if err != nil {
			wingetErr = err
		} else if code != 0 && code != 0x8A150014 {
			wingetErr = fmt.Errorf("WinGet list: 0x%08X %s", code, logTail(out))
		} else {
			wingetItems = parseInventory(out, wanted)
		}
		if wingetErr != nil {
			r.Error = wingetErr.Error()
			log(r.Error)
		}
	}
	var installed map[string]string
	if hasCustom && ctx.Err() == nil {
		installed, localErr = env.local(ctx)
		if localErr != nil {
			log(localErr.Error())
		}
	}
	for _, a := range apps {
		if ctx.Err() != nil {
			break
		}
		switch {
		case a.Kind == wingetKind:
			item, found := wingetItems[strings.ToLower(a.Package)]
			if wingetErr != nil {
				item = inventoryItem{State: stateUnknown, Detail: wingetErr.Error()}
			} else if !found {
				item = inventoryItem{State: stateMissing}
			} else {
				item = policyVersion(item, a.Version)
			}
			r.Items[a.ID] = item
		case a.Detect == "":
			r.Items[a.ID] = inventoryItem{State: stateUnknown, Detail: "Chybí název pro detekci."}
		case localErr != nil:
			r.Items[a.ID] = inventoryItem{State: stateUnknown, Detail: localErr.Error()}
		default:
			r.Items[a.ID] = inspectCustom(ctx, a, installed)
		}
	}
	return r
}

func inspectCustom(ctx context.Context, a app, installed map[string]string) inventoryItem {
	current, found := installed[strings.ToLower(a.Detect)]
	if !found {
		return inventoryItem{State: stateMissing}
	}
	item := inventoryItem{State: stateInstalled, Installed: current}
	target := a.Version
	if a.Latest {
		version, err := liveVersion(ctx, a)
		if err != nil {
			item.State, item.Detail = stateUnknown, err.Error()
			return item
		}
		target = version
	} else if a.Kind == feedKind {
		r, err := getRelease(ctx, a.Location)
		if err != nil {
			item.State, item.Detail = stateUnknown, err.Error()
			return item
		}
		target = r.Version
	}
	if target != "" {
		if cmp, ok := compareVersions(current, target); !ok {
			item.State, item.Detail = stateUnknown, "Čísla verzí nelze spolehlivě porovnat."
		} else if cmp < 0 {
			item.Available, item.State = target, stateAvailable
		} else {
			item.State = stateLatest
		}
	}
	return item
}

func logTail(out string) string {
	lines := strings.Split(cleanOutput(out), "\n")
	out = strings.Join(slices.DeleteFunc(lines, func(s string) bool {
		s = strings.TrimSpace(s)
		return s == "" || s == "|" || s == "/" || s == "-" || s == "\\" ||
			strings.ContainsAny(s, "█▒")
	}), "\n")
	runes := []rune(out)
	if len(runes) > 2400 {
		return string(runes[len(runes)-2400:])
	}
	return out
}

func runApps(ctx context.Context, env environment, apps []app, locale string, mode operation,
	background bool, embedded *zip.Reader, log func(string), progress func(int, int)) result {
	lang := contextLanguage(ctx)
	r := result{}
	check := report{Items: map[string]inventoryItem{}}
	if mode != remove {
		progress(0, len(apps))
		log(tr(lang, "Zjišťuji aktuální stav vybraných aplikací."))
		check = inspect(ctx, env, apps, log)
	}
	for i, a := range apps {
		if ctx.Err() != nil {
			log(tr(lang, "Zastaveno. Již provedené změny zůstávají v systému."))
			break
		}
		progress(i, len(apps))
		log(fmt.Sprintf("[%d/%d] %s", i+1, len(apps), a.Name))
		if background && a.Interactive {
			r.skip++
			log("  " + tr(lang, "Instalační průvodce vyžaduje ruční spuštění aktualizace."))
			continue
		}
		item := check.Items[a.ID]
		if mode == update && item.State != stateAvailable {
			if item.State == stateUnknown {
				r.recordFailure(a)
				log("  " + tr(lang, "Stav aktualizace se nepodařilo ověřit.") + " " + tr(lang, item.Detail))
			} else {
				r.skip++
				log("  " + tr(lang, item.State))
			}
			continue
		}
		already := mode == install && (item.State == stateLatest || item.State == stateLocked || (item.State == stateInstalled && !a.Latest))
		status := "skip"
		var err error
		if a.retryExtrasOnly {
			log("  " + tr(lang, "Opakuji kopírování vlastních souborů."))
		} else if already {
			log("  " + tr(lang, item.State))
		} else if a.Kind != wingetKind && a.Detect != "" && item.State == stateUnknown && a.Kind != feedKind && !a.Latest && mode != remove {
			err = errors.New(tr(lang, "Stav nelze ověřit.") + " " + tr(lang, item.Detail))
		} else {
			status, err = installOne(ctx, env, a, item, locale, mode, background, embedded, log)
		}
		if err != nil {
			r.recordFailure(a)
			log("  " + tr(lang, "Chyba: ") + translatedError(lang, err.Error()))
			continue
		}
		// The package can also apply configuration to a program that was already installed.
		if len(a.Extras) > 0 && mode != remove && status != "pending-reboot" {
			copied, kept, err := deployExtras(ctx, env, a, embedded)
			log("  " + tr(lang, "Přílohy: zkopírováno %d, ponecháno %d.", copied, kept))
			if err != nil {
				if status == "reboot" {
					r.reboot++
				}
				a.retryExtrasOnly = true
				r.recordFailure(a)
				log("  " + tr(lang, "Přílohy nelze dokončit: ") + translatedError(lang, err.Error()))
				continue
			}
			if status == "skip" && copied > 0 {
				status = "done"
			}
		}
		switch status {
		case "done":
			r.done++
			log("  " + tr(lang, "Hotovo"))
		case "skip":
			r.skip++
			log("  " + tr(lang, "Bez změny"))
		case "reboot":
			r.done++
			r.reboot++
			log("  " + tr(lang, "Hotovo. Dokončení vyžaduje ruční restart."))
		case "pending-reboot":
			r.recordFailure(a)
			r.reboot++
			log("  " + tr(lang, "Instalace vyžaduje restart. Po restartu spusťte balíček znovu."))
		}
	}
	if ctx.Err() == nil {
		progress(len(apps), len(apps))
	}
	log(r.summary(lang))
	return r
}

func deployExtras(ctx context.Context, env environment, a app, embedded *zip.Reader) (int, int, error) {
	if env.root == nil {
		return 0, 0, errors.New("kořen aplikace nelze určit")
	}
	root, err := env.root(ctx, a)
	if err != nil {
		return 0, 0, err
	}
	copied, kept, err := applyExtras(ctx, a, root, embedded)
	if errors.Is(err, os.ErrPermission) {
		err = fmt.Errorf("%s: %w", tr(contextLanguage(ctx), "Windows nepovolil zápis do složky aplikace. Spusťte správce nebo balíček s odpovídajícím oprávněním"), err)
	}
	return copied, kept, err
}

func installOne(ctx context.Context, env environment, a app, item inventoryItem, locale string, mode operation,
	background bool, embedded *zip.Reader, log func(string)) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if a.Kind == wingetKind {
		action := "install"
		if mode == remove {
			action = "uninstall"
		} else if mode == update {
			action = "upgrade"
		}
		args := []string{action, "--id", a.Package, "--exact", "--source", "winget", "--accept-source-agreements"}
		if a.ManualSetup && !background && mode != remove {
			args = append(args, "--interactive")
			if a.InstallPath != "" {
				args = append(args, "--location", a.InstallPath)
			}
		} else {
			args = append(args, "--silent", "--disable-interactivity")
		}
		if mode != remove {
			args = append(args, "--accept-package-agreements")
			if a.Version != "" {
				args = append(args, "--version", a.Version)
			}
			if locale != "" {
				args = append(args, "--locale", locale)
			}
		}
		out, code, err := env.winget(context.WithoutCancel(ctx), args...)
		if err != nil {
			return "", err
		}
		if tail := logTail(out); tail != "" {
			log(tail)
		}
		switch code {
		case 0:
			return "done", nil
		case 0x8A15002B, 0x8A150061, 0x8A15010D:
			return "skip", nil
		case 0x8A150109:
			return "reboot", nil
		case 0x8A15010A:
			return "pending-reboot", nil
		case 0x8A150014:
			if mode == remove {
				return "skip", nil
			}
		}
		return "", errors.New(tr(contextLanguage(ctx), "WinGet skončil s kódem 0x%08X (%s)", code, strconv.FormatUint(uint64(code), 10)))
	}
	if mode == remove {
		return "", errors.New("vlastní instalátor odinstalujte v Nastavení Windows")
	}
	if a.Kind == portableKind {
		return setupPortable(ctx, env, a, embedded, log)
	}
	if a.Kind == feedKind {
		r, err := getRelease(ctx, a.Location)
		if err != nil {
			return "", err
		}
		if item.Installed != "" {
			cmp, ok := compareVersions(item.Installed, r.Version)
			if !ok {
				return "", errors.New("nelze ověřit verzi nainstalované aplikace")
			}
			if cmp >= 0 {
				return "skip", nil
			}
		} else if item.State != stateMissing {
			return "", errors.New("nelze ověřit nainstalovanou verzi")
		}
		a.Location, a.Hash = r.URL, r.Hash
	}
	dir, err := os.MkdirTemp("", "Kamdar-Installer-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	var path string
	if a.Latest {
		if background {
			env.web.approve = nil
		}
		pending, staged, err := env.web.stage(ctx, a, dir)
		if err != nil {
			return "", err
		}
		a, path = pending, staged
		if cmp, ok := compareVersions(item.Installed, a.Version); ok && cmp >= 0 {
			return "skip", nil
		}
	} else {
		path = filepath.Join(dir, "setup."+a.Type)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		if a.Kind == localKind {
			err = copyLocalInstaller(f, a, embedded)
		} else {
			err = getInstaller(ctx, f, a.Location, a.Hash)
		}
		closeErr := f.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	if a.Signer != "" {
		if err := env.verify(ctx, path, a.Signer); err != nil {
			return "", err
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if a.Interactive || a.ManualSetup {
		log("  " + tr(contextLanguage(ctx), "Čekám na dokončení instalačního průvodce…"))
	}
	out, code, err := env.setup(context.WithoutCancel(ctx), a, path, background)
	if err != nil {
		return "", err
	}
	if tail := logTail(out); tail != "" {
		log(tail)
	}
	switch code {
	case 0:
		return "done", nil
	case 3010:
		return "reboot", nil
	case 1641:
		return "", errors.New("instalátor ohlásil zahájený restart")
	default:
		return "", errors.New(tr(contextLanguage(ctx), "instalátor skončil s kódem %d", code))
	}
}

func copyLocalInstaller(dst io.Writer, a app, embedded *zip.Reader) error {
	var src io.ReadCloser
	var err error
	if a.Embedded {
		if embedded == nil {
			return errors.New("chybí vložený instalátor")
		}
		src, err = embedded.Open(entryName(a))
	} else {
		src, err = os.Open(a.Location)
	}
	if err != nil {
		return err
	}
	defer src.Close()
	if file, ok := src.(*os.File); ok {
		if st, err := file.Stat(); err != nil || !st.Mode().IsRegular() {
			return errors.New("instalátor musí být běžný soubor")
		}
	}
	_, err = copyChecked(dst, src, a.Hash)
	return err
}
