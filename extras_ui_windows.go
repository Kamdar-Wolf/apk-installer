package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

type folderDialog struct {
	owner, root uintptr
	display     *uint16
	title       *uint16
	flags       uint32
	callback    uintptr
	data        uintptr
	image       int32
}

func (u *ui) chooseFolder() string {
	return u.chooseFolderWithTitle(u.t("Vyberte složku"))
}

func (u *ui) chooseFolderWithTitle(title string) string {
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		u.alert(u.t("Výběr složky se nepodařilo otevřít."))
		return ""
	}
	defer ole.NewProc("CoUninitialize").Call()
	var shown, full [260]uint16
	dlg := folderDialog{owner: u.h, display: &shown[0], title: utf16(title), flags: 1 | 0x40}
	id, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&dlg)))
	runtime.KeepAlive(dlg)
	if id == 0 {
		return ""
	}
	defer ole.NewProc("CoTaskMemFree").Call(id)
	ok, _, _ := shell.NewProc("SHGetPathFromIDListW").Call(id, uintptr(unsafe.Pointer(&full[0])))
	if ok == 0 {
		u.alert(u.t("Vybraná složka nemá místní cestu."))
		return ""
	}
	return syscall.UTF16ToString(full[:])
}

func (u *ui) renderDetails() {
	u.label(idDetailsHeading, "Název a popis na kartě")
	u.label(idDescLabel, "Krátký popis (CZ)")
	u.edit(idDesc, u.form.Description)
	u.label(idDescENLabel, "Krátký popis (EN)")
	u.edit(idDescEN, u.form.DescriptionEN)
	u.button(idUseDetails, "Použít popisy")
	u.button(idBack, "Zpět")
}

func (u *ui) layoutDetails(y int) {
	w, h := u.width, u.height
	u.place(idDetailsHeading, 21, y+1, w-42, 25)
	u.place(idDescLabel, 21, y+49, w-42, 21)
	u.place(idDesc, 20, y+73, w-40, 28)
	u.place(idDescENLabel, 21, y+119, w-42, 21)
	u.place(idDescEN, 20, y+143, w-40, 28)
	u.place(idBack, 20, h-66, 104, 31)
	u.place(idUseDetails, w-194, h-66, 174, 31)
}

func (u *ui) readDetails() {
	u.form.Description, u.form.DescriptionEN = u.value(idDesc), u.value(idDescEN)
}

func (u *ui) renderExtras() {
	u.label(idExtraRootLabel, "Kořen aplikace (volitelné ruční určení)")
	u.edit(idExtraRoot, u.form.Root)
	if u.form.Kind == portableKind {
		enableWindow.Call(u.controls[idExtraRoot], 0)
	}
	u.button(idExtraRootBrowse, "Vybrat složku…")
	if u.form.Kind == portableKind {
		enableWindow.Call(u.controls[idExtraRootBrowse], 0)
	}
	u.label(idExtraRegLabel, "Přesný název v registru (volitelné)")
	u.edit(idExtraReg, u.form.RegistryName)
	u.label(idExtraRootHint, "Nechte prázdné pro automatické zjištění. Pokud Windows složku neurčí, správce se zeptá při instalaci.")
	u.table(idExtrasTable, []string{"Zdrojový soubor nebo složka", "Cíl", "Přepsání"}, false)
	for i, x := range u.form.Extras {
		policy := u.t("Ponechat")
		if x.Overwrite {
			policy = u.t("Ano")
		}
		row := u.row(idExtrasTable, i, []string{x.Source, x.Target, policy}, false)
		if i == u.extraIndex && row >= 0 {
			u.selectRow(idExtrasTable, row)
		}
	}
	u.button(idExtraAddFile, "Přidat soubor")
	u.button(idExtraAddFolder, "Přidat složku")
	u.button(idExtraEdit, "Upravit")
	u.button(idExtraDelete, "Odebrat")
	u.button(idExtraUseList, "Použít vlastní soubory")
	u.button(idBack, "Zpět")
}

func (u *ui) layoutExtras(y int) {
	w, h := u.width, u.height
	u.place(idExtraRootLabel, 21, y, w-42, 21)
	u.place(idExtraRoot, 20, y+23, w-211, 27)
	u.place(idExtraRootBrowse, w-180, y+22, 160, 29)
	u.place(idExtraRegLabel, 21, y+58, w-42, 21)
	u.place(idExtraReg, 20, y+80, w-40, 27)
	u.place(idExtraRootHint, 21, y+116, w-42, 40)
	u.place(idExtrasTable, 20, y+158, w-40, h-y-269)
	u.setWidths(idExtrasTable, (w-140)*55/100, (w-140)*45/100, 92)
	for i, id := range []int{idExtraAddFile, idExtraAddFolder, idExtraEdit, idExtraDelete} {
		u.place(id, 20+i*133, h-103, 125, 29)
	}
	u.place(idBack, 20, h-65, 104, 30)
	u.place(idExtraUseList, w-206, h-65, 186, 30)
}

func (u *ui) readExtraRoot() {
	u.form.Root, u.form.RegistryName = u.value(idExtraRoot), u.value(idExtraReg)
}

func (u *ui) renderExtraEdit() {
	u.label(idExtraSourceLabel, "Zdrojový soubor nebo složka")
	u.edit(idExtraSource, u.extraDraft.Source)
	browse := "Vybrat soubor…"
	if u.extraDraft.Directory {
		browse = "Vybrat složku…"
	}
	u.button(idExtraBrowse, browse)
	u.label(idExtraTargetLabel, "Cíl vůči kořeni aplikace")
	u.edit(idExtraTarget, u.extraDraft.Target)
	u.label(idExtraHint, "Cesta musí vést uvnitř kořene aplikace, například i_view64.ini nebo Plugins\\MojeRozsireni.")
	u.checkbox(idExtraOverwrite, "Přepsat existující soubor")
	u.setCheck(idExtraOverwrite, u.extraDraft.Overwrite)
	u.button(idExtraSave, "Uložit přílohu")
	u.button(idBack, "Zpět")
}

func (u *ui) layoutExtraEdit(y int) {
	w, h := u.width, u.height
	u.place(idExtraSourceLabel, 21, y+1, w-42, 22)
	u.place(idExtraSource, 20, y+26, w-211, 27)
	u.place(idExtraBrowse, w-180, y+25, 160, 29)
	u.place(idExtraTargetLabel, 21, y+75, w-42, 22)
	u.place(idExtraTarget, 20, y+98, w-40, 27)
	u.place(idExtraHint, 21, y+135, w-42, 40)
	u.place(idExtraOverwrite, 20, y+180, w-40, 30)
	u.place(idBack, 20, h-66, 104, 31)
	u.place(idExtraSave, w-194, h-66, 174, 31)
}

func (u *ui) readExtra() {
	u.extraDraft.Source, u.extraDraft.Target = u.value(idExtraSource), u.value(idExtraTarget)
	u.extraDraft.Overwrite = u.check(idExtraOverwrite)
}

func (u *ui) pickExtra(directory bool) string {
	if directory {
		return u.chooseFolder()
	}
	p, err := u.fileDialog(false, "Všechny soubory (*.*)|*.*", "", "")
	if err != nil {
		u.alert(err.Error())
		return ""
	}
	return p
}

func (u *ui) addExtra(directory bool) {
	u.readExtraRoot()
	path := u.pickExtra(directory)
	if path == "" {
		return
	}
	u.extraIndex = -1
	u.extraDraft = extra{Source: path, Target: filepath.Base(path), Directory: directory}
	u.render(extraEditPage)
}

func (u *ui) saveExtra() {
	u.readExtra()
	x := u.extraDraft
	x.Target = filepath.FromSlash(slashPath(x.Target))
	if !validRelative(x.Target) {
		u.alert(u.t("Cesta musí vést uvnitř kořene aplikace, například i_view64.ini nebo Plugins\\MojeRozsireni."))
		return
	}
	if !filepath.IsAbs(x.Source) || !safeText(x.Source, 4096) {
		u.alert(u.t("příloha vyžaduje místní soubor nebo složku"))
		return
	}
	info, err := os.Lstat(x.Source)
	if err != nil || isLink(info) || info.IsDir() != x.Directory || (!x.Directory && !info.Mode().IsRegular()) {
		u.alert(u.t("Soubor nebo složka už nejsou dostupné."))
		return
	}
	for i, other := range u.form.Extras {
		if i != u.extraIndex && strings.EqualFold(slashPath(other.Target), slashPath(x.Target)) {
			u.alert(u.t("duplicitní cíl přílohy: %s", x.Target))
			return
		}
	}
	extras := append([]extra(nil), u.form.Extras...)
	if u.extraIndex < 0 {
		if len(extras) >= 100 {
			u.alert(u.t("nejvýše 100 připojených položek na aplikaci"))
			return
		}
		extras = append(extras, x)
		u.extraIndex = len(extras) - 1
	} else {
		extras[u.extraIndex] = x
	}
	u.form.Extras = extras
	u.render(extrasPage)
}

func (u *ui) editExtra(deleteEntry bool) {
	u.readExtraRoot()
	i := u.selectedDataIndex(idExtrasTable)
	if i < 0 || i >= len(u.form.Extras) {
		u.alert(u.t("Vyberte přílohu v seznamu."))
		return
	}
	u.extraIndex = i
	if deleteEntry {
		v := append([]extra(nil), u.form.Extras[:i]...)
		u.form.Extras = append(v, u.form.Extras[i+1:]...)
		u.extraIndex = min(i, len(u.form.Extras)-1)
		u.render(extrasPage)
		return
	}
	u.extraDraft = u.form.Extras[i]
	u.render(extraEditPage)
}

func (u *ui) useExtras() {
	u.readExtraRoot()
	if !validRoot(u.form.Root) {
		u.alert(u.t("Cesta je neplatná. Zadejte úplnou cestu nebo podporovanou proměnnou Windows."))
		return
	}
	if err := validateExtras(u.form, false); err != nil {
		u.alert(err.Error())
		return
	}
	u.render(editorPage)
}

func (u *ui) extraCount() string {
	if len(u.form.Extras) == 0 {
		return u.t("Vlastní soubory")
	}
	return u.t("Přílohy (%d)", len(u.form.Extras))
}
