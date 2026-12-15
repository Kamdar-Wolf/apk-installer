package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type portableApp struct {
	Folder   extra  `json:"folder"`
	Entry    string `json:"entry,omitempty"`
	Shortcut bool   `json:"shortcut,omitempty"`
}

func portablePayload(a app) app {
	// The separate archive namespace cannot collide with any catalog ID.
	p := a.Portable.Folder
	p.Target = "portable"
	return app{ID: "@" + a.ID, Extras: []extra{p}}
}

func validatePortable(a app, packed bool) error {
	p := a.Portable
	if p == nil || !p.Folder.Directory || p.Folder.Target != "" || a.Root == "" ||
		a.Package != "" || a.Location != "" || a.Type != "" || a.Hash != "" ||
		a.Signer != "" || a.WebSource != "" || a.Interactive || a.Embedded || a.Track ||
		a.Detect != "" || len(a.Args) != 0 {
		return errors.New("neplatná konfigurace přenosné složky")
	}
	if err := validateExtras(portablePayload(a), packed); err != nil {
		return err
	}
	if p.Entry == "" && !p.Shortcut {
		return nil
	}
	if !validRelative(p.Entry) || !strings.EqualFold(filepath.Ext(p.Entry), ".exe") {
		return errors.New("pro zástupce vyberte EXE uvnitř přenosné složky")
	}
	if packed {
		for _, file := range p.Folder.Entries {
			if !file.Dir && strings.EqualFold(slashPath(file.Path), slashPath(p.Entry)) {
				return nil
			}
		}
		return errors.New("v balíčku chybí EXE pro zástupce")
	}
	return nil
}

func packPortable(ctx context.Context, z *zip.Writer, a app) (app, int, error) {
	p, n, err := packExtras(ctx, z, portablePayload(a))
	if err != nil {
		return a, 0, err
	}
	settings := *a.Portable
	settings.Folder = p.Extras[0]
	settings.Folder.Target = ""
	a.Portable = &settings
	return a, n, validatePortable(a, true)
}

func setupPortable(ctx context.Context, env environment, a app, z *zip.Reader, log func(string)) (string, error) {
	if env.root == nil {
		return "", errors.New("kořen aplikace nelze určit")
	}
	root, err := env.root(ctx, a)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(root) || !validRelative(filepath.Base(root)) {
		return "", errors.New("vyberte cílovou složku pro přenosnou aplikaci")
	}
	if z == nil {
		source := resolvedPortablePath(a.Portable.Folder.Source)
		destination := resolvedPortablePath(root)
		if atOrBelow(source, destination) || atOrBelow(destination, source) {
			return "", errors.New("zdroj a cíl přenosné aplikace se nesmí překrývat")
		}
	}
	payload := portablePayload(a)
	payload.Extras[0].Target = filepath.Base(root)
	copied, kept, err := applyExtras(ctx, payload, filepath.Dir(root), z)
	log(tr(contextLanguage(ctx), "Přenosná složka: zkopírováno %d, ponecháno %d.", copied, kept))
	if err != nil {
		return "", err
	}
	if a.Portable.Shortcut {
		entry, err := portableEntryPath(root, a.Portable.Entry)
		if err != nil {
			return "", err
		}
		if env.shortcut == nil {
			return "", errors.New("zástupce nelze vytvořit")
		}
		if err := env.shortcut(ctx, a, entry); err != nil {
			return "", err
		}
		return "done", nil
	}
	if copied == 0 {
		return "skip", nil
	}
	return "done", nil
}

func portableEntryPath(root, relative string) (string, error) {
	if !validRelative(relative) || !strings.EqualFold(filepath.Ext(relative), ".exe") {
		return "", errors.New("pro zástupce vyberte EXE uvnitř přenosné složky")
	}
	path := root
	parts := strings.Split(slashPath(relative), "/")
	for i, part := range parts {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if isLink(info) || (i < len(parts)-1 && !info.IsDir()) || (i == len(parts)-1 && !info.Mode().IsRegular()) {
			return "", fmt.Errorf("neplatný soubor pro zástupce: %s", relative)
		}
	}
	return path, nil
}

func resolvedPortablePath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolvedPortablePath(parent), filepath.Base(path))
}
