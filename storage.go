package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const sourcesDir = "Zdroje"

type sourceVisitor func(string, bool, string) (string, error)

func mapSources(apps []app, visit sourceVisitor) ([]app, error) {
	out := slices.Clone(apps)
	for i := range out {
		a := &out[i]
		var err error
		if a.Kind == localKind && !a.Embedded {
			a.Location, err = visit(a.Location, false, a.Hash)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", a.Name, err)
			}
		}
		a.Extras = slices.Clone(a.Extras)
		for j := range a.Extras {
			x := &a.Extras[j]
			x.Source, err = visit(x.Source, x.Directory, "")
			if err != nil {
				return nil, fmt.Errorf("%s: %w", a.Name, err)
			}
		}
		if a.Portable != nil {
			p := *a.Portable
			p.Folder.Source, err = visit(p.Folder.Source, true, "")
			if err != nil {
				return nil, fmt.Errorf("%s: %w", a.Name, err)
			}
			a.Portable = &p
		}
	}
	return out, nil
}

func catalogSources(dir string, apps []app) ([]app, error) {
	return mapSources(apps, func(name string, _ bool, _ string) (string, error) {
		if filepath.IsAbs(name) { // Profiles and catalogs saved by older releases.
			return name, nil
		}
		name = slashPath(name)
		if !validRelative(name) || !strings.HasPrefix(name, sourcesDir+"/") {
			return "", fmt.Errorf("neplatná cesta ke zdroji: %s", name)
		}
		return filepath.Join(dir, filepath.FromSlash(name)), nil
	})
}

func relativeSources(dir string, apps []app) ([]app, error) {
	return mapSources(apps, func(path string, _ bool, _ string) (string, error) {
		root := filepath.Join(dir, sourcesDir)
		if !atOrBelow(root, path) || filepath.Clean(path) == root {
			return "", fmt.Errorf("zdroj je mimo složku %s: %s", sourcesDir, path)
		}
		name, err := filepath.Rel(dir, path)
		return filepath.ToSlash(name), err
	})
}

func storeCatalog(dir string, next config, migrate bool) (config, []string, error) {
	root := filepath.Join(dir, sourcesDir)
	if info, err := os.Lstat(root); err == nil {
		if !info.IsDir() || isLink(info) {
			return next, nil, fmt.Errorf("složka %s musí být skutečný adresář", sourcesDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return next, nil, err
	}
	var created, missing []string
	committed := false
	defer func() {
		if !committed {
			for _, path := range created {
				os.RemoveAll(path)
			}
		}
	}()
	type sourceKey struct {
		path, hash string
		directory  bool
	}
	stored := make(map[sourceKey]string)
	apps, err := mapSources(next.Apps, func(path string, directory bool, hash string) (string, error) {
		path = filepath.Clean(path)
		if atOrBelow(root, path) && path != root {
			return path, nil
		}
		key := sourceKey{path, hash, directory}
		if previous := stored[key]; previous != "" {
			return previous, nil
		}
		name := filepath.Base(path)
		if !filepath.IsAbs(path) || !validRelative(name) {
			return "", fmt.Errorf("neplatná cesta ke zdroji: %s", path)
		}
		id, err := newID()
		if err != nil {
			return "", err
		}
		folder := filepath.Join(root, id)
		dst := filepath.Join(folder, name)
		_, err = os.Lstat(path)
		if migrate && errors.Is(err, os.ErrNotExist) {
			missing = append(missing, path)
			stored[key] = dst
			return dst, nil
		}
		if err != nil {
			return "", err
		}
		if directory && atOrBelow(resolvedPortablePath(path), resolvedPortablePath(root)) {
			return "", errors.New("zdrojová složka nesmí obsahovat úložiště instalátoru")
		}
		if err := os.MkdirAll(root, 0700); err != nil {
			return "", err
		}
		if err := os.Mkdir(folder, 0700); err != nil {
			return "", err
		}
		created = append(created, folder)
		if hash != "" {
			err = writeAtomic(dst, false, func(file *os.File) error {
				src, err := openExtraSource(path)
				if err != nil {
					return err
				}
				defer src.Close()
				_, err = copyChecked(file, src, hash)
				return err
			})
		} else {
			payload := app{Extras: []extra{{Source: path, Target: name, Directory: directory}}}
			_, _, err = applyExtras(context.Background(), payload, folder, nil)
		}
		if err != nil {
			return "", err
		}
		stored[key] = dst
		return dst, nil
	})
	if err != nil {
		return next, nil, err
	}
	next.Apps = apps
	onDisk := next
	onDisk.Selected = nil
	onDisk.Apps, err = relativeSources(dir, apps)
	if err != nil {
		return next, nil, err
	}
	if err = writeJSON(filepath.Join(dir, "katalog.json"), onDisk); err != nil {
		return next, nil, err
	}
	committed = true
	return next, missing, nil
}
