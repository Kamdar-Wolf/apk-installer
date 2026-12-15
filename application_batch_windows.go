package main

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

type applicationBatch struct {
	apps    []app
	mode    operation
	locale  string
	payload *zip.Reader
}

func (u *ui) retryFailures() {
	if u.retryBatch == nil || u.busy {
		return
	}
	u.runApplicationBatch(*u.retryBatch)
}

// A single prompt keeps vendor defaults available for the entire batch.
func (u *ui) prepareInstallation(batch applicationBatch) {
	if u.busy || len(batch.apps) == 0 {
		return
	}
	if batch.mode != remove {
		message := u.t("Chcete zvolit umístění jednotlivých aplikací?") + "\n\n" +
			u.t("Ano – nabídnout volbu pro jednotlivé aplikace") + "\n" +
			u.t("Ne – použít výchozí režim vydavatele nebo nastavení z katalogu") + "\n" +
			u.t("Storno – nespouštět instalaci")
		if slices.ContainsFunc(batch.apps, func(a app) bool { return a.Kind == wingetKind }) {
			message += "\n\n" + u.t("Spuštěním souhlasíte s licenčními podmínkami, které WinGet přijme během instalace.")
		}
		answer := dialogBox(u.h, message, "Kamdar Installer", 0x23|0x100)
		if answer != 6 && answer != 7 {
			return
		}
		if answer == 6 {
			batch.apps = slices.Clone(batch.apps)
			for i := range batch.apps {
				a := &batch.apps[i]
				text := u.t("%s: Otevřít instalačního průvodce a vybrat složku, pokud to vydavatel umožňuje?", a.Name)
				if a.Kind == portableKind || a.Kind == wingetKind {
					text = u.t("%s: Vybrat vlastní instalační složku? Zrušením výběru složky se použije výchozí umístění nebo instalační průvodce.", a.Name)
				}
				answer := dialogBox(u.h, text, "Kamdar Installer", 0x23)
				if answer != 6 && answer != 7 {
					return
				}
				if answer != 6 {
					continue
				}
				a.ManualSetup = true
				if a.Kind == portableKind || a.Kind == wingetKind {
					a.InstallPath = u.chooseFolderWithTitle(u.t("%s: Vyberte instalační složku", a.Name))
					if a.Kind == portableKind && a.InstallPath != "" {
						a.Root = a.InstallPath
					}
				}
			}
		}
	}
	u.runApplicationBatch(batch)
}

func (u *ui) attachmentRoot(ctx context.Context, a app) (string, error) {
	root, err := windowsEnv.root(ctx, a)
	if err == nil || a.Kind == portableKind || ctx.Err() != nil {
		return root, err
	}
	selected := make(chan string, 1)
	u.queue(func() {
		if ctx.Err() != nil {
			return
		}
		path := u.chooseFolderWithTitle(u.t("%s: Vyberte skutečnou složku aplikace pro vlastní soubory", a.Name))
		selected <- path
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case path := <-selected:
		if path == "" {
			return "", errors.New(tr(contextLanguage(ctx), "%s Vyberte ji při opakování neúspěšných položek.", err.Error()))
		}
		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() || !validRoot(path) {
			return "", errors.New(tr(contextLanguage(ctx), "Vybraná složka nemá místní cestu."))
		}
		return path, nil
	}
}

func (u *ui) runApplicationBatch(batch applicationBatch) {
	if u.busy || len(batch.apps) == 0 {
		return
	}
	files := tracked(u.c.Apps)
	manager := u.packaged == nil
	env := windowsEnv
	env.root = u.attachmentRoot
	env.web = u.webInstallPolicy()
	u.start(true, func(ctx context.Context, log func(string)) (string, func(), error) {
		r := runApps(ctx, env, batch.apps, batch.locale, batch.mode, false, batch.payload, log, u.setProgress)
		var fresh *report
		if manager && ctx.Err() == nil && len(files) > 0 {
			log(tr(contextLanguage(ctx), "Obnovuji přehled aktualizací."))
			snapshot := inspect(ctx, windowsEnv, files, log)
			if ctx.Err() == nil {
				if err := writeJSON(filepath.Join(u.dir, "aktualizace.json"), snapshot); err != nil {
					log(tr(contextLanguage(ctx), "Nelze uložit přehled: ") + err.Error())
				}
				fresh = &snapshot
			}
		}
		return r.summary(contextLanguage(ctx)), func() {
			u.retryBatch = nil
			if len(r.failedApps) > 0 {
				retry := batch
				retry.apps = slices.Clone(r.failedApps)
				if retry.mode == update {
					retry.mode = install
				}
				u.retryBatch = &retry
			}
			if fresh != nil {
				u.report = *fresh
			}
		}, nil
	})
}
