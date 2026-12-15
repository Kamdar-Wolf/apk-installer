package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var appKinds = []string{wingetKind, localKind, urlKind, feedKind, portableKind}

func (u *ui) openEditor(a *app) {
	u.editID = ""
	u.editorGeneration++
	u.installerAdvanced = false
	u.form = app{Kind: urlKind, Category: "Vlastní", Track: true, Latest: true}
	if a != nil {
		u.editID, u.form = a.ID, *a
		u.installerAdvanced = a.Kind == urlKind && a.WebSource == ""
	} else if u.category != "" {
		u.form.Category = u.category
	}
	u.render(editorPage)
}

func (u *ui) renderEditor() {
	a := u.form
	title := "Přidat aplikaci do katalogu"
	if u.editID != "" {
		title = "Upravit záznam aplikace"
	}
	u.label(idFormTitle, title)
	u.button(idDetails, "Podrobnosti")
	u.button(idFiles, u.extraCount())
	u.label(idKindLabel, "Zdroj instalace")
	u.combo(idKind, []string{"WinGet", "Místní soubor", "Z webu (EXE/MSI)", "HTTPS zdroj verzí", "Přenosná složka"})
	if i := slices.Index(appKinds, a.Kind); i >= 0 {
		u.setCombo(idKind, i)
	}
	u.label(idNameLabel, "Název aplikace")
	u.edit(idName, a.Name)
	u.button(idBack, "Zpět")
	if a.Kind == portableKind {
		u.label(idCategoryLabel, "Kategorie aplikace")
		u.edit(idCategory, u.t(a.Category))
		u.renderPortableEditor(a)
		return
	}
	if !u.installerAdvanced && (a.Kind == urlKind || a.Kind == localKind) {
		if a.Kind == urlKind {
			u.label(idSourceLabel, "Odkaz na instalátor (HTTPS)")
			u.edit(idSource, a.WebSource)
			u.checkbox(idWebLatest, "Při instalaci hledat aktuální verzi na tomto odkazu")
			u.setCheck(idWebLatest, a.Latest)
			u.label(idEditorHint, "Vložte HTTPS adresu EXE, MSI nebo stránky ke stažení. U seznamu verzí ponechte zapnuté hledání aktuální verze.")
		} else {
			u.label(idSourceLabel, "Cesta k instalátoru")
			u.edit(idSource, a.Location)
			u.button(idBrowse, "Vybrat soubor…")
			u.label(idEditorHint, "Vyberte nebo přetáhněte soubor EXE či MSI. Údaje se načtou při uložení.")
		}
		u.button(idWebMode, "Pokročilé nastavení")
		if a.Hash != "" {
			u.button(idWebRefresh, "Znovu načíst údaje")
			u.label(idWebInfo, webMetadataLine(u.lang(), a))
			u.button(idSaveApp, "Uložit aplikaci")
		} else {
			u.button(idSaveApp, "Načíst a uložit")
		}
		return
	}
	u.label(idCategoryLabel, "Kategorie aplikace")
	u.edit(idCategory, u.t(a.Category))
	u.label(idVersionLabel, "Verze (volitelné)")
	u.edit(idVersion, a.Version)
	u.checkbox(idTrack, "Sledovat aktualizace")
	u.setCheck(idTrack, a.Track)
	u.button(idSaveApp, "Uložit aplikaci")
	if a.Kind == urlKind || a.Kind == localKind {
		u.button(idWebMode, "Jednoduchý režim")
	}
	if a.Kind == wingetKind {
		u.label(idSourceLabel, "Přesné ID balíčku WinGet")
		u.edit(idSource, a.Package)
		u.button(idFind, "Najít ve WinGet")
		u.label(idEditorHint, "Například VideoLAN.VLC nebo Notepad++.Notepad++. Prázdná verze dovolí instalovat aktuální verzi. Vyplněná verze omezuje aktualizaci na zadané vydání.")
		return
	}
	where := "Cesta k instalátoru"
	if a.Kind == urlKind {
		where = "HTTPS adresa instalačního souboru"
	} else if a.Kind == feedKind {
		enableWindow.Call(u.controls[idVersion], 0)
		where = "HTTPS adresa JSON zdroje verzí"
	}
	u.label(idSourceLabel, where)
	u.edit(idSource, a.Location)
	if a.Kind == localKind {
		u.button(idBrowse, "Vybrat soubor…")
	}
	u.label(idTypeLabel, "Typ instalátoru")
	u.combo(idType, []string{"EXE", "MSI"})
	if a.Type == "msi" {
		u.setCombo(idType, 1)
	}
	u.label(idDetectLabel, "Název v seznamu aplikací Windows")
	u.edit(idDetect, a.Detect)
	certLabel := "Otisk podpisového certifikátu (volitelné)"
	if a.Kind == feedKind {
		certLabel = "Otisk certifikátu vydavatele (povinné)"
		u.label(idEditorHint, "Zdroj JSON vrací version, url a sha256. Pro EXE uveďte argumenty pro tichý režim a potlačení restartu. Jeden argument patří na jeden řádek.")
	} else {
		u.label(idHashLabel, "SHA-256 instalačního souboru")
		u.edit(idHash, a.Hash)
		if a.Kind == localKind {
			u.button(idCalc, "Spočítat")
		}
		u.checkbox(idWebInteractive, "Spustit EXE s instalačním průvodcem")
		u.setCheck(idWebInteractive, a.Interactive)
		u.label(idEditorHint, "Pro tichou instalaci EXE zadejte přepínače výrobce, jeden na řádek. Pro běžnou instalaci zapněte průvodce. MSI má tichý režim vestavěný.")
	}
	u.label(idSignerLabel, certLabel)
	u.edit(idSigner, a.Signer)
	u.label(idArgsLabel, "Argumenty instalátoru (jeden na řádek)")
	h := u.control(idArgs, "Edit", strings.Join(a.Args, "\r\n"), wsTab|wsVScroll|4|0x40|0x1000, wsEdge)
	sendW.Call(h, 0xC5, 8000, 0)
}

func (u *ui) layoutEditor(y int) {
	w, h := u.width, u.height
	x := 20
	right := w/2 + 5
	leftW := right - x - 12
	rightW := w - right - 20
	u.place(idFormTitle, x, y-2, w-319, 23)
	u.place(idDetails, w-292, y-6, 116, 28)
	u.place(idFiles, w-166, y-6, 146, 28)
	u.place(idKindLabel, x, y+28, leftW, 20)
	u.place(idKind, x, y+48, leftW, 190)
	if u.form.Kind == portableKind {
		u.place(idNameLabel, x, y+79, leftW, 20)
		u.place(idName, x, y+99, leftW, 25)
		u.place(idCategoryLabel, right, y+79, rightW, 20)
		u.place(idCategory, right, y+99, rightW, 25)
		u.layoutPortableEditor(y, w, h)
		return
	}
	if !u.installerAdvanced && (u.form.Kind == urlKind || u.form.Kind == localKind) {
		u.place(idWebMode, w-205, y+47, 185, 29)
		u.place(idNameLabel, x, y+83, w-40, 20)
		u.place(idName, x, y+105, w-40, 26)
		u.place(idSourceLabel, x, y+145, w-40, 20)
		if u.form.Kind == localKind {
			u.place(idSource, x, y+167, w-205, 26)
			u.place(idBrowse, w-175, y+166, 155, 28)
		} else {
			u.place(idSource, x, y+167, w-40, 26)
		}
		offset := 0
		if u.form.Kind == urlKind {
			u.place(idWebLatest, x, y+200, w-40, 26)
			offset = 24
		}
		u.place(idEditorHint, x, y+208+offset, w-40, 43)
		u.place(idWebInfo, x, y+253+offset, w-40, 23)
		u.place(idWebRefresh, x, y+279+offset, 171, 29)
		u.place(idBack, x, h-66, 94, 29)
		u.place(idSaveApp, w-188, h-66, 168, 29)
		return
	}
	u.place(idCategoryLabel, right, y+28, rightW, 20)
	u.place(idCategory, right, y+48, rightW, 25)
	u.place(idNameLabel, x, y+79, leftW, 20)
	u.place(idName, x, y+99, leftW, 25)
	u.place(idVersionLabel, right, y+79, rightW, 20)
	u.place(idVersion, right, y+99, rightW, 25)
	u.place(idSourceLabel, x, y+130, w-40, 20)
	if u.form.Kind == wingetKind || u.form.Kind == localKind {
		u.place(idSource, x, y+150, w-191, 25)
		u.place(idBrowse, w-164, y+149, 144, 27)
		if u.form.Kind == localKind {
			u.place(idWebMode, w-186, y+355, 166, 27)
		}
		u.place(idFind, w-164, y+149, 144, 27)
	} else if u.form.Kind == urlKind {
		u.place(idSource, x, y+150, w-213, 25)
		u.place(idWebMode, w-186, y+149, 166, 27)
	} else {
		u.place(idSource, x, y+150, w-40, 25)
	}
	if u.form.Kind != wingetKind {
		u.place(idDetectLabel, x, y+181, leftW, 20)
		u.place(idDetect, x, y+201, leftW, 25)
		u.place(idTypeLabel, right, y+181, rightW, 20)
		u.place(idType, right, y+201, rightW, 90)
		u.place(idHashLabel, x, y+234, leftW, 20)
		if u.form.Kind == localKind {
			u.place(idHash, x, y+254, leftW-85, 25)
			u.place(idCalc, right-91, y+253, 79, 27)
		} else {
			u.place(idHash, x, y+254, leftW, 25)
		}
		if u.form.Kind == feedKind {
			u.place(idSignerLabel, x, y+234, leftW, 20)
			u.place(idSigner, x, y+254, leftW, 25)
		} else {
			u.place(idSignerLabel, x, y+286, leftW, 20)
			u.place(idSigner, x, y+306, leftW, 25)
		}
		u.place(idArgsLabel, right, y+234, rightW, 20)
		u.place(idArgs, right, y+254, rightW, 73)
		u.place(idWebInteractive, right, y+334, rightW, 26)
	}
	hintY := y + 212
	if u.form.Kind != wingetKind {
		hintY = y + 365
		if h-y < 480 {
			hintY = -200
		}
	}
	u.place(idEditorHint, x, hintY, w-40, 48)
	u.place(idBack, x, h-66, 94, 29)
	u.place(idTrack, 126, h-66, 217, 29)
	u.place(idSaveApp, w-168, h-66, 148, 29)
}

func (u *ui) readForm() app {
	a := u.form
	if a.Kind == portableKind {
		p := *a.Portable
		p.Folder.Source, p.Folder.Overwrite = u.value(idSource), u.check(idPortableOverwrite)
		p.Entry, p.Shortcut = u.value(idPortableEntry), u.check(idPortableShortcut)
		a.Portable = &p
		a.Name, a.Root, a.Category = u.value(idName), u.value(idPortableTarget), u.value(idCategory)
		if a.Category == u.t(u.form.Category) {
			a.Category = u.form.Category
		}
		return a
	}
	if a.Kind == localKind && !u.installerAdvanced {
		name, path := u.value(idName), u.value(idSource)
		if !strings.EqualFold(a.Location, path) {
			a.Hash, a.Signer, a.Type, a.Version, a.Publisher, a.Detect = "", "", "", "", "", ""
			a.Args, a.Interactive = nil, false
		} else if a.Detect == a.Name {
			a.Detect = name
		}
		a.Name, a.Location = name, path
		return a
	}
	if a.Kind == urlKind && !u.installerAdvanced {
		name, address := u.value(idName), u.value(idSource)
		a.Latest = u.check(idWebLatest)
		if a.WebSource != address {
			a.Location, a.Hash, a.Signer, a.Type, a.Version, a.Publisher, a.Detect = "", "", "", "", "", "", ""
			a.Args = nil
			a.Interactive, a.AutoInno = false, false
		} else if a.Detect == a.Name {
			a.Detect = name
		}
		a.Name, a.WebSource = name, address
		return a
	}
	a.Name, a.Version, a.Track = u.value(idName), u.value(idVersion), u.check(idTrack)
	category := u.value(idCategory)
	if category != u.t(a.Category) {
		a.Category = category
		if u.lang() == "en" {
			for _, known := range defaultCatalog() {
				if category == u.t(known.Category) {
					a.Category = known.Category
					break
				}
			}
			if category == u.t("Vlastní") {
				a.Category = "Vlastní"
			}
		}
	}
	if a.Kind == wingetKind {
		a.Package = strings.TrimSpace(strings.Trim(u.value(idSource), "\uFEFF\u200B\u200E\u200F"))
		a.Type = ""
		return a
	}
	location, hash := u.value(idSource), u.value(idHash)
	if a.Kind == urlKind && a.Location != location {
		a.WebSource = ""
		a.Publisher = ""
		a.Latest = false
	}
	a.Location, a.Hash, a.Signer = location, hash, strings.ReplaceAll(u.value(idSigner), " ", "")
	a.Detect = u.value(idDetect)
	a.Type = "exe"
	if u.comboIndex(idType) == 1 {
		a.Type = "msi"
	}
	a.Interactive = a.Type == "exe" && u.check(idWebInteractive)
	a.Args = nil
	for _, line := range strings.Split(strings.ReplaceAll(widgetText(u.controls[idArgs]), "\r\n", "\n"), "\n") {
		if arg := strings.TrimSpace(line); arg != "" {
			a.Args = append(a.Args, arg)
		}
	}
	return a
}

func (u *ui) switchKind() {
	index := u.comboIndex(idKind)
	if index < 0 || index >= len(appKinds) || appKinds[index] == u.form.Kind {
		return
	}
	old := u.readForm()
	u.installerAdvanced = false
	u.form = app{ID: old.ID, Name: old.Name, Category: old.Category, Track: old.Track, Kind: appKinds[index], Description: old.Description, DescriptionEN: old.DescriptionEN, Root: old.Root, RegistryName: old.RegistryName, Extras: old.Extras}
	if u.form.Kind == urlKind {
		u.form.Latest = true
	}
	if u.form.Kind == portableKind {
		u.form.Type, u.form.Track = "", false
		u.form.Portable = &portableApp{Folder: extra{Directory: true}}
	}
	u.render(editorPage)
}

func (u *ui) browseInstaller() {
	path, err := u.fileDialog(false, "Instalační soubory (*.exe; *.msi)|*.exe;*.msi", "", "")
	if err != nil {
		u.alert(err.Error())
		return
	}
	if path == "" {
		return
	}
	u.set(idSource, path)
	u.set(idHash, "")
	u.setCombo(idType, 0)
	if strings.EqualFold(filepath.Ext(path), ".msi") {
		u.setCombo(idType, 1)
	}
	if u.value(idName) == "" {
		u.set(idName, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	}
}

func (u *ui) calculateHash() {
	path := u.value(idSource)
	if !filepath.IsAbs(path) {
		u.alert("Nejprve vyberte místní instalátor.")
		return
	}
	u.start(false, func(ctx context.Context, log func(string)) (string, func(), error) {
		hash, err := hashFile(path)
		return "SHA-256 vypočten.", func() {
			if u.page == editorPage && u.value(idSource) == path {
				u.set(idHash, hash)
			}
		}, err
	})
}

func (u *ui) saveEditor() {
	a := u.readForm()
	if a.Kind == portableKind && filepath.IsAbs(a.Portable.Folder.Source) {
		folderName := filepath.Base(a.Portable.Folder.Source)
		if a.Name == "" {
			a.Name = folderName
		}
		if a.Root == "" {
			a.Root = `%LOCALAPPDATA%\Programs\` + portableName(a.Name)
		}
	}
	if a.ID == "" {
		id, err := newID()
		if err != nil {
			u.alert(err.Error())
			return
		}
		a.ID = id
	}
	if a.Kind == urlKind && !u.installerAdvanced && a.Hash == "" {
		u.loadWebApp(a)
		return
	}
	if a.Kind == localKind && a.Hash == "" {
		u.loadLocalApp(a)
		return
	}
	u.commitApp(a)
}

func (u *ui) commitApp(a app) {
	next := u.c
	next.Apps = slices.Clone(next.Apps)
	index := slices.IndexFunc(next.Apps, func(v app) bool { return v.ID == a.ID })
	duplicate := -1
	for i, existing := range next.Apps {
		if i == index || !sameCatalogSource(a, existing) {
			continue
		}
		if index >= 0 || duplicate >= 0 {
			u.alert("Tento zdroj už v katalogu mají jiné položky. Upravte přímo odpovídající záznam.")
			return
		}
		duplicate = i
	}
	if duplicate >= 0 {
		prev := next.Apps[duplicate]
		if !u.confirm(u.t("Stejný zdroj používá „%s“. Aktualizovat tento záznam?", prev.Name)) {
			return
		}
		index, a.ID = duplicate, prev.ID
		a.Category, a.Description, a.DescriptionEN, a.Track = prev.Category, prev.Description, prev.DescriptionEN, prev.Track
		if a.Kind != portableKind {
			a.Root, a.RegistryName = prev.Root, prev.RegistryName
		}
		if len(a.Extras) == 0 {
			a.Extras = prev.Extras
		}
	}
	if index >= 0 {
		next.Apps[index] = a
	} else {
		next.Apps = append(next.Apps, a)
	}
	if err := validateSet(next.Apps, false); err != nil {
		u.alert(err.Error())
		return
	}
	if a.Kind == localKind {
		fi, err := os.Lstat(a.Location)
		if err != nil || isLink(fi) || !fi.Mode().IsRegular() {
			u.alert("Zvolený místní instalátor není dostupný.")
			return
		}
	}
	if a.Kind == portableKind {
		fi, err := os.Lstat(a.Portable.Folder.Source)
		if err != nil || isLink(fi) || !fi.IsDir() {
			u.alert("Nejdřív vyberte zdrojovou složku.")
			return
		}
		if a.Portable.Entry != "" {
			if _, err := portableEntryPath(a.Portable.Folder.Source, a.Portable.Entry); err != nil {
				u.alert(err.Error())
				return
			}
		}
	}
	generation := u.editorGeneration
	finished := func() {
		delete(u.report.Items, a.ID)
		if u.page != editorPage || u.editorGeneration != generation {
			return
		}
		u.status = "Aplikace uložena."
		u.filter, u.category, u.selectedOnly = "", "", false
		if u.editorGeneration != u.dropEditor {
			u.droppedPaths = nil
		}
		if !u.nextDropped() {
			u.render(catalogPage)
		}
	}
	if _, err := relativeSources(u.dir, []app{a}); err == nil {
		if u.saveCatalogEdit(next) {
			finished()
		}
		return
	}
	u.start(false, func(ctx context.Context, log func(string)) (string, func(), error) {
		log(tr(contextLanguage(ctx), "Ukládám vlastní zdroje vedle instalátoru."))
		stored, _, err := storeCatalog(u.dir, next, false)
		return "Aplikace uložena.", func() {
			u.recordCatalogEdit(stored)
			finished()
		}, err
	})
}

func (u *ui) refreshSearch() {
	h := u.controls[idSearchTable]
	sendW.Call(h, lvmDeleteAll, 0, 0)
	for i, a := range u.searchResults {
		u.row(idSearchTable, i, []string{a.Name, a.Package}, false)
	}
	if len(u.searchResults) > 0 {
		u.selectRow(idSearchTable, 0)
	}
}

func (u *ui) searchCatalog() {
	term := u.value(idSearchTerm)
	if term == "" || !safeText(term, 240) || strings.HasPrefix(term, "-") {
		u.alert("Zadejte název aplikace nebo její ID.")
		return
	}
	u.start(false, func(ctx context.Context, log func(string)) (string, func(), error) {
		out, code, err := windowsEnv.winget(ctx, "search", "--query", term, "--source", "winget", "--count", "40",
			"--accept-source-agreements", "--disable-interactivity")
		if err == nil && code != 0 && code != 0x8A150014 {
			err = fmt.Errorf("%s", tr(contextLanguage(ctx), "WinGet search skončil s kódem 0x%08X. %s", code, logTail(out)))
		}
		items := searchFromOutput(out)
		return tr(contextLanguage(ctx), "Nalezeno %d balíčků.", len(items)), func() {
			if u.page == searchPage {
				u.searchResults = items
				u.refreshSearch()
			}
		}, err
	})
}

func (u *ui) useSearch() {
	i := u.selectedDataIndex(idSearchTable)
	if i < 0 || i >= len(u.searchResults) {
		u.alert("Označte výsledek hledání.")
		return
	}
	found := u.searchResults[i]
	for _, a := range u.c.Apps {
		if strings.EqualFold(a.Package, found.Package) && a.ID != u.editID {
			u.openEditor(&a)
			u.status = "Aplikace už je v katalogu."
			u.footer()
			return
		}
	}
	u.form.Name, u.form.Package = found.Name, found.Package
	u.render(editorPage)
}
