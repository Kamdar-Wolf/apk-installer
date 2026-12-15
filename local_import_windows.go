package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func inspectLocalInstaller(ctx context.Context, path string) (webInspection, error) {
	file, err := os.Lstat(path)
	if err != nil {
		return webInspection{}, err
	}
	if isLink(file) || !file.Mode().IsRegular() {
		return webInspection{}, errors.New("Zvolený místní instalátor není dostupný.")
	}
	kind := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	result := webInspection{URL: path, Kind: kind}
	switch kind {
	case "exe":
		result.Inno, err = inspectEXE(path)
		if err != nil {
			return webInspection{}, err
		}
	case "msi":
	default:
		return webInspection{}, errors.New("Vyberte soubor EXE nebo MSI.")
	}
	result.Hash, err = hashFile(path)
	if err != nil {
		return webInspection{}, err
	}
	result.Metadata, err = readWebMetadata(ctx, path, kind)
	if err != nil {
		return webInspection{}, err
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(file, current) || file.Size() != current.Size() || !file.ModTime().Equal(current.ModTime()) {
		return webInspection{}, errors.New("Zdrojový soubor nebo složka se změnily.")
	}
	return result, nil
}

func (u *ui) loadLocalApp(a app) {
	if !filepath.IsAbs(a.Location) {
		u.alert("Vyberte cestu k místnímu instalátoru.")
		return
	}
	generation := u.editorGeneration
	advanced := u.installerAdvanced
	u.start(false, func(ctx context.Context, log func(string)) (string, func(), error) {
		log(tr(contextLanguage(ctx), "Načítám údaje místního instalátoru…"))
		found, err := inspectLocalInstaller(ctx, a.Location)
		if err != nil {
			return "", nil, err
		}
		return "Údaje instalátoru načteny.", func() {
			if u.page != editorPage || u.editorGeneration != generation || u.form.Kind != localKind || u.installerAdvanced != advanced {
				return
			}
			current := u.readForm()
			if !strings.EqualFold(current.Location, a.Location) {
				return
			}
			current.ID = a.ID
			if current.Name == "" {
				current.Name = found.Metadata.Product
				if current.Name == "" {
					current.Name = strings.TrimSuffix(filepath.Base(a.Location), filepath.Ext(a.Location))
				}
			}
			record := populateWebApp(current, found)
			if advanced {
				if current.Detect != "" {
					record.Detect = current.Detect
				}
				if current.Version != "" {
					record.Version = current.Version
				}
				if len(current.Args) > 0 || current.Interactive {
					record.Args, record.Interactive = current.Args, current.Interactive
				}
				if current.Signer != "" {
					record.Signer = current.Signer
				}
			}
			u.form = record
			u.render(editorPage)
			u.commitApp(record)
		}, nil
	})
}

func (u *ui) renderPortableEditor(a app) {
	u.label(idSourceLabel, "Zdrojová složka přenosné aplikace")
	u.edit(idSource, a.Portable.Folder.Source)
	u.button(idPortableBrowse, "Vybrat složku…")
	u.label(idPortableTargetLabel, "Kam zkopírovat aplikaci na tomto počítači (volitelné)")
	u.edit(idPortableTarget, a.Root)
	u.checkbox(idPortableOverwrite, "Přepsat existující soubory")
	u.setCheck(idPortableOverwrite, a.Portable.Folder.Overwrite)
	u.checkbox(idPortableShortcut, "Přidat zástupce do nabídky Start")
	u.setCheck(idPortableShortcut, a.Portable.Shortcut)
	u.label(idPortableEntryLabel, "Relativní cesta k hlavnímu EXE pro zástupce")
	u.edit(idPortableEntry, a.Portable.Entry)
	u.button(idPortablePickEntry, "Vybrat hlavní EXE…")
	u.button(idSaveApp, "Uložit aplikaci")
	u.label(idEditorHint, "Zdroj je složka s připravenou aplikací. Kamdar ji uloží do Zdroje a při instalaci zkopíruje její obsah do vybraného cíle. Prázdné pole použije %LOCALAPPDATA%\\Programs\\NázevAplikace.")
}

func (u *ui) layoutPortableEditor(y, w, h int) {
	u.place(idSourceLabel, 20, y+132, w-40, 20)
	u.place(idSource, 20, y+152, w-205, 26)
	u.place(idPortableBrowse, w-175, y+151, 155, 28)
	u.place(idPortableTargetLabel, 20, y+190, w-40, 20)
	u.place(idPortableTarget, 20, y+210, w-40, 26)
	u.place(idPortableOverwrite, 20, y+244, w/2-30, 26)
	u.place(idPortableShortcut, w/2+5, y+244, w/2-25, 26)
	u.place(idPortableEntryLabel, 20, y+278, w-40, 20)
	u.place(idPortableEntry, 20, y+298, w-205, 26)
	u.place(idPortablePickEntry, w-175, y+297, 155, 28)
	if y+378 < h-66 {
		u.place(idEditorHint, 20, y+336, w-40, 42)
	}
	u.place(idBack, 20, h-66, 94, 29)
	u.place(idSaveApp, w-188, h-66, 168, 29)
}

func (u *ui) browsePortable() {
	path := u.chooseFolder()
	if path == "" {
		return
	}
	u.set(idSource, path)
	name := filepath.Base(path)
	if u.value(idName) == "" {
		u.set(idName, name)
	}
	u.set(idPortableEntry, "")
}

func (u *ui) pickPortableEntry() {
	root := u.value(idSource)
	if !filepath.IsAbs(root) {
		u.alert("Nejdřív vyberte zdrojovou složku.")
		return
	}
	path, err := u.fileDialog(false, "Program (*.exe)|*.exe", "exe", "")
	if err != nil {
		u.alert(err.Error())
		return
	}
	if path == "" {
		return
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !validRelative(rel) {
		u.alert("pro zástupce vyberte EXE uvnitř přenosné složky")
		return
	}
	if _, err := portableEntryPath(root, rel); err != nil {
		u.alert(err.Error())
		return
	}
	u.set(idPortableEntry, rel)
	u.setCheck(idPortableShortcut, true)
}
