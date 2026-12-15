package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const extraCountLimit = 8000
const packageMetadataLimit = 16 << 20

type extra struct {
	Source    string        `json:"source,omitempty"`
	Target    string        `json:"target"`
	Directory bool          `json:"directory,omitempty"`
	Overwrite bool          `json:"overwrite,omitempty"`
	Entries   []packedExtra `json:"entries,omitempty"`
}

type packedExtra struct {
	Path string `json:"path"`
	Dir  bool   `json:"directory,omitempty"`
	Hash string `json:"sha256,omitempty"`
}

type copySource struct {
	item   int
	entry  int
	data   packedExtra
	source string
}

var rootVariables = []string{"LOCALAPPDATA", "APPDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA", "USERPROFILE"}
var deviceName = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|COM[1-9¹²³]|LPT[1-9¹²³])$`)

func slashPath(name string) string { return strings.ReplaceAll(name, "\\", "/") }

func validRelative(name string) bool {
	if len(name) == 0 || len(name) > 1600 {
		return false
	}
	for _, part := range strings.Split(slashPath(name), "/") {
		base, _, _ := strings.Cut(part, ".")
		if part == "" || part == "." || part == ".." || strings.TrimRight(part, ". ") != part ||
			deviceName.MatchString(strings.TrimRight(base, " ")) ||
			strings.ContainsAny(part, ":<>|\"?*") || strings.ContainsFunc(part, func(r rune) bool { return r < 32 }) {
			return false
		}
	}
	return true
}

func validRoot(root string) bool {
	if root == "" {
		return true
	}
	if !safeText(root, 1600) {
		return false
	}
	path := slashPath(root)
	for _, variable := range rootVariables {
		prefix := "%" + variable + "%"
		if strings.EqualFold(path, prefix) {
			return true
		}
		if len(path) > len(prefix) && strings.EqualFold(path[:len(prefix)+1], prefix+"/") {
			return validRelative(path[len(prefix)+1:])
		}
	}
	// The catalog is portable, including when its schema is tested outside Windows.
	if len(path) > 3 && path[1:3] == ":/" &&
		((path[0] >= 'a' && path[0] <= 'z') || (path[0] >= 'A' && path[0] <= 'Z')) {
		return validRelative(strings.TrimSuffix(path[3:], "/"))
	}
	return false
}

func expandRoot(root string, getenv func(string) string) (string, error) {
	if !validRoot(root) || root == "" {
		return "", errors.New("invalid application root")
	}
	if root[0] != '%' {
		return filepath.Clean(root), nil
	}
	name, tail, _ := strings.Cut(root[1:], "%")
	base := getenv(strings.ToUpper(name))
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("Windows: %%%s%%", name)
	}
	rel := strings.TrimPrefix(slashPath(tail), "/")
	return filepath.Join(base, filepath.FromSlash(rel)), nil
}

func validateExtras(a app, packed bool) error {
	if !validRoot(a.Root) || !safeText(a.RegistryName, 256) {
		return errors.New("neplatný kořen aplikace nebo název pro detekci")
	}
	if len(a.Extras) > 100 {
		return errors.New("nejvýše 100 připojených položek na aplikaci")
	}
	var files []copySource
	for i, x := range a.Extras {
		if !validRelative(x.Target) {
			return errors.New("cíl musí být relativní cesta uvnitř zvoleného kořene")
		}
		if !packed {
			if !filepath.IsAbs(x.Source) || !safeText(x.Source, 4096) || len(x.Entries) != 0 {
				return errors.New("příloha vyžaduje místní soubor nebo složku")
			}
			files = append(files, copySource{item: i, data: packedExtra{Dir: x.Directory}})
			continue
		}
		if x.Source != "" || len(x.Entries) == 0 || (!x.Directory && len(x.Entries) != 1) ||
			len(files)+len(x.Entries) > extraCountLimit {
			return errors.New("neplatná vložená příloha")
		}
		for j, item := range x.Entries {
			if (j == 0 && (item.Path != "" || item.Dir != x.Directory)) ||
				(j > 0 && !validRelative(item.Path)) ||
				(item.Dir && item.Hash != "") || (!item.Dir && !hashPattern.MatchString(item.Hash)) {
				return errors.New("neplatný obsah vložené přílohy")
			}
			files = append(files, copySource{item: i, entry: j, data: item})
		}
	}
	return validateDestinations(a, files)
}

func extraDestination(x extra, item packedExtra) string {
	name := slashPath(x.Target)
	if item.Path != "" {
		name += "/" + slashPath(item.Path)
	}
	return name
}

func validateDestinations(a app, files []copySource) error {
	paths := map[string]bool{}
	for _, item := range files {
		path := strings.ToLower(extraDestination(a.Extras[item.item], item.data))
		if _, exists := paths[path]; exists {
			return fmt.Errorf("duplicitní cíl přílohy: %s", path)
		}
		paths[path] = item.data.Dir
	}
	for path := range paths {
		for part, _, ok := cutParent(path); ok; part, _, ok = cutParent(part) {
			if dir, exists := paths[part]; exists && !dir {
				return fmt.Errorf("cíl přílohy je uvnitř souboru: %s", part)
			}
		}
	}
	return nil
}

func cutParent(path string) (string, string, bool) {
	index := strings.LastIndexByte(path, '/')
	if index == -1 {
		return "", path, false
	}
	return path[:index], path[index+1:], true
}

func collectExtras(ctx context.Context, a app, packaged bool) ([]copySource, error) {
	var files []copySource
	appendEntry := func(f copySource) error {
		if len(files) >= extraCountLimit {
			return errors.New("příliš mnoho položek uvnitř příloh")
		}
		if f.data.Path != "" && !validRelative(f.data.Path) {
			return fmt.Errorf("neplatná cesta v příloze: %s", f.data.Path)
		}
		files = append(files, f)
		return ctx.Err()
	}
	for i, x := range a.Extras {
		if packaged {
			for j, item := range x.Entries {
				if err := appendEntry(copySource{item: i, entry: j, data: item}); err != nil {
					return nil, err
				}
			}
			continue
		}
		info, err := os.Lstat(x.Source)
		if err != nil {
			return nil, err
		}
		if isLink(info) || info.IsDir() != x.Directory {
			return nil, fmt.Errorf("zdroj přílohy změnil typ nebo je odkaz: %s", x.Source)
		}
		j := 0
		err = filepath.WalkDir(x.Source, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if isLink(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
				return fmt.Errorf("příloha obsahuje odkaz nebo zvláštní soubor: %s", path)
			}
			rel, err := filepath.Rel(x.Source, path)
			if err != nil {
				return err
			}
			if rel == "." {
				rel = ""
			}
			err = appendEntry(copySource{item: i, entry: j, data: packedExtra{Path: filepath.ToSlash(rel), Dir: info.IsDir()}, source: path})
			j++
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return files, validateDestinations(a, files)
}

func extraEntryName(a app, item, entry int) string {
	return fmt.Sprintf("extras/%s/%d/%d", a.ID, item, entry)
}

func openExtraSource(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if isLink(info) || !info.Mode().IsRegular() {
		return nil, errors.New("příloha musí být běžný soubor")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) {
		f.Close()
		return nil, errors.New("příloha se během čtení změnila")
	}
	return f, nil
}

type contextReader struct {
	context.Context
	r io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func copyExtra(ctx context.Context, dst io.Writer, src io.Reader, expected string) (string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(contextReader{ctx, src}, installerLimit+1))
	if err != nil {
		return "", err
	}
	hash := hex.EncodeToString(h.Sum(nil))
	if n > installerLimit {
		return "", errors.New("příloha přesahuje 4 GiB")
	}
	if expected != "" && !strings.EqualFold(hash, expected) {
		return "", errors.New("nesouhlasí SHA-256 přílohy")
	}
	return hash, nil
}

func packExtras(ctx context.Context, z *zip.Writer, a app) (app, int, error) {
	files, err := collectExtras(ctx, a, false)
	if err != nil {
		return a, 0, err
	}
	a.Extras = append([]extra(nil), a.Extras...)
	for i := range a.Extras {
		a.Extras[i].Source = ""
	}
	for _, file := range files {
		item := file.data
		if !item.Dir {
			hash, err := writeExtra(ctx, z, a, file)
			if err != nil {
				return a, 0, err
			}
			item.Hash = hash
		}
		x := &a.Extras[file.item]
		x.Entries = append(x.Entries, item)
	}
	return a, len(files), nil
}

func writeExtra(ctx context.Context, z *zip.Writer, a app, file copySource) (string, error) {
	src, err := openExtraSource(file.source)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := z.CreateHeader(&zip.FileHeader{Name: extraEntryName(a, file.item, file.entry), Method: zip.Deflate})
	if err != nil {
		return "", err
	}
	return copyExtra(ctx, dst, src, "")
}

func atOrBelow(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func extraDestinationConflicts(a app, dst string) bool {
	dst = filepath.Clean(dst)
	resolved, err := filepath.EvalSymlinks(filepath.Dir(dst))
	if err == nil {
		dst = filepath.Join(resolved, filepath.Base(dst))
	}
	for _, x := range a.Extras {
		src := filepath.Clean(x.Source)
		if resolved, err := filepath.EvalSymlinks(src); err == nil {
			src = resolved
		}
		if strings.EqualFold(src, dst) || (x.Directory && atOrBelow(src, dst)) {
			return true
		}
	}
	return false
}

func applyExtras(ctx context.Context, a app, root string, z *zip.Reader) (copied, kept int, err error) {
	var files []copySource
	files, err = collectExtras(ctx, a, z != nil)
	if err != nil {
		return
	}
	if !filepath.IsAbs(root) {
		return 0, 0, errors.New("kořen aplikace musí být absolutní cesta")
	}
	if err = os.MkdirAll(root, 0755); err != nil {
		return
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return
	}
	for _, f := range files {
		if err = ctx.Err(); err != nil {
			return
		}
		x := a.Extras[f.item]
		rel := extraDestination(x, f.data)
		path, exists, pathErr := prepareExtraPath(root, rel, f.data.Dir)
		if pathErr != nil {
			return copied, kept, fmt.Errorf("%s: %w", rel, pathErr)
		}
		if f.data.Dir {
			if !exists {
				copied++
			}
			continue
		}
		if exists && !x.Overwrite {
			kept++
			continue
		}
		if copyErr := applyExtraFile(ctx, a, f, path, z, x.Overwrite); copyErr != nil {
			if !x.Overwrite && errors.Is(copyErr, fs.ErrExist) {
				kept++
				continue
			}
			return copied, kept, fmt.Errorf("%s: %w", rel, copyErr)
		}
		copied++
	}
	return
}

func prepareExtraPath(root, relative string, dir bool) (path string, exists bool, err error) {
	if !validRelative(relative) {
		return "", false, errors.New("neplatná cílová cesta")
	}
	parts := strings.Split(slashPath(relative), "/")
	path = root
	for i, part := range parts {
		path = filepath.Join(path, part)
		last := i == len(parts)-1
		mustBeDir := !last || dir
		info, err := os.Lstat(path)
		switch {
		case err == nil:
			if isLink(info) || (mustBeDir && !info.IsDir()) || (!mustBeDir && !info.Mode().IsRegular()) {
				return "", false, errors.New("cíl je odkaz nebo má jiný typ souboru")
			}
			if last {
				return path, true, nil
			}
		case errors.Is(err, os.ErrNotExist):
			if !mustBeDir {
				return path, false, nil
			}
			if err := os.Mkdir(path, 0755); err != nil {
				return "", false, err
			}
		default:
			return "", false, err
		}
	}
	return path, false, nil
}

func applyExtraFile(ctx context.Context, a app, f copySource, path string, z *zip.Reader, overwrite bool) error {
	var src io.ReadCloser
	var err error
	if z != nil {
		src, err = z.Open(extraEntryName(a, f.item, f.entry))
	} else {
		src, err = openExtraSource(f.source)
	}
	if err != nil {
		return err
	}
	defer src.Close()
	return writeAtomic(path, overwrite, func(dst *os.File) error {
		_, err := copyExtra(ctx, dst, src, f.data.Hash)
		return err
	})
}
