package main

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"unsafe"
)

type catalogSnapshot struct {
	apps    []app
	removed []string
}

func (u *ui) markedIDs() []string {
	h := u.controls[idTable]
	if h == 0 || u.page != catalogPage {
		return nil
	}
	var ids []string
	row := -1
	for {
		r, _, _ := sendW.Call(h, lvmGetNext, uintptr(row), lvisSelected)
		row = int(int32(r))
		if row < 0 {
			return ids
		}
		if index := u.dataIndex(idTable, row); index >= 0 && index < len(u.visible) {
			ids = append(ids, u.visible[index].ID)
		}
	}
}

func (u *ui) changeMarkedChecks(checked bool) {
	ids := u.markedIDs()
	if len(ids) == 0 {
		u.alert("Označte řádky v katalogu.")
		return
	}
	u.changeSelection(updateCatalogChecks(u.c.Selected, ids, checked))
}

func (u *ui) deleteMarked() {
	ids := u.markedIDs()
	if len(ids) == 0 {
		u.alert("Označte řádky v katalogu.")
		return
	}
	if !u.confirm(u.t("Odebrat z katalogu označené položky (%d)?", len(ids))) {
		return
	}
	next := u.c
	next.Apps = slices.DeleteFunc(slices.Clone(next.Apps), func(a app) bool { return slices.Contains(ids, a.ID) })
	next.Selected = liveCatalogIDs(next.Apps, next.Selected)
	if u.saveCatalogEdit(next) {
		u.status = u.t("Odebráno z katalogu: %d", len(ids))
		u.render(catalogPage)
	}
}

func (u *ui) saveCatalogEdit(next config) bool {
	previous := u.c
	if !u.save(next) {
		return false
	}
	u.pushCatalogUndo(previous, u.c)
	return true
}

func (u *ui) recordCatalogEdit(next config) {
	u.pushCatalogUndo(u.c, next)
	u.c = next
}

func (u *ui) pushCatalogUndo(previous, next config) {
	s := catalogSnapshot{apps: slices.Clone(previous.Apps)}
	for _, id := range previous.Selected {
		if !slices.Contains(next.Selected, id) {
			s.removed = append(s.removed, id)
		}
	}
	u.catalogUndo = append(u.catalogUndo, s)
	if len(u.catalogUndo) > 20 {
		u.catalogUndo = u.catalogUndo[len(u.catalogUndo)-20:]
	}
}

func (u *ui) undoCatalog() {
	if u.busy || len(u.catalogUndo) == 0 {
		return
	}
	i := len(u.catalogUndo) - 1
	snapshot := u.catalogUndo[i]
	next := u.c
	next.Apps = snapshot.apps
	next.Selected = liveCatalogIDs(next.Apps, append(slices.Clone(next.Selected), snapshot.removed...))
	if u.save(next) {
		u.catalogUndo = u.catalogUndo[:i]
		u.status = "Změna katalogu vrácena."
		u.render(catalogPage)
	}
}

func (u *ui) moveMarked(ids []string, category string) {
	next := u.c
	next.Apps = slices.Clone(next.Apps)
	n := 0
	for i, a := range next.Apps {
		if a.Category != category && slices.Contains(ids, a.ID) {
			next.Apps[i].Category = category
			n++
		}
	}
	if n > 0 && u.saveCatalogEdit(next) {
		u.status = u.t("Přesunuto do kategorie „%s“: %d", u.t(category), n)
		u.render(catalogPage)
	}
}

func (u *ui) catalogKey(vk uint16) {
	if u.busy {
		return
	}
	ctrl, _, _ := user32.NewProc("GetKeyState").Call(0x11)
	switch {
	case vk == 0x2E:
		u.deleteMarked()
	case vk == 0x41 && ctrl&0x8000 != 0:
		item := listItem{stateMask: lvisSelected, state: lvisSelected}
		sendW.Call(u.controls[idTable], lvmSetState, ^uintptr(0), uintptr(unsafe.Pointer(&item)))
		runtime.KeepAlive(item)
	case vk == 0x5A && ctrl&0x8000 != 0:
		u.undoCatalog()
	}
}

func (u *ui) renderPresets() {
	u.label(idPresetTitle, "Instalační sestavy")
	u.label(idPresetHint, "Načtením sestavy zaškrtnete její aplikace v aktuálním katalogu.")
	u.table(idPresetTable, []string{"Název sestavy", "Počet aplikací"}, false)
	for i, p := range u.c.Presets {
		u.row(idPresetTable, i, []string{p.Name, fmt.Sprint(len(liveCatalogIDs(u.c.Apps, p.IDs)))}, false)
	}
	u.label(idPresetLabel, "Název pro uložení aktuálního výběru")
	u.edit(idPresetName, "")
	u.button(idPresetSave, "Uložit výběr")
	u.button(idPresetLoad, "Načíst sestavu")
	u.button(idPresetDelete, "Smazat sestavu")
	u.button(idBack, "Zpět")
}

func (u *ui) layoutPresets(y int) {
	w, h := u.width, u.height
	u.place(idPresetTitle, 21, y, w-42, 24)
	u.place(idPresetHint, 21, y+30, w-42, 30)
	u.place(idPresetTable, 20, y+65, w-40, h-y-235)
	u.setWidths(idPresetTable, w-245, 180)
	u.place(idPresetLabel, 21, h-154, w-42, 21)
	u.place(idPresetName, 20, h-130, w-206, 28)
	u.place(idPresetSave, w-173, h-130, 153, 28)
	u.place(idBack, 20, h-66, 104, 31)
	u.place(idPresetDelete, w-337, h-66, 146, 31)
	u.place(idPresetLoad, w-181, h-66, 161, 31)
}

func (u *ui) savePreset() {
	name := u.value(idPresetName)
	if name == "" || !safeText(name, 100) {
		u.alert("Zadejte název sestavy.")
		return
	}
	if len(u.c.Selected) == 0 {
		u.alert("Nejdřív zaškrtněte aplikace pro sestavu.")
		return
	}
	next := u.c
	next.Presets = slices.Clone(next.Presets)
	p := installPreset{Name: name, IDs: slices.Clone(next.Selected)}
	if i := slices.IndexFunc(next.Presets, func(item installPreset) bool { return strings.EqualFold(item.Name, name) }); i >= 0 {
		if !u.confirm(u.t("Přepsat sestavu „%s“?", p.Name)) {
			return
		}
		next.Presets[i] = p
	} else {
		next.Presets = append(next.Presets, p)
	}
	if u.save(next) {
		u.status = "Sestava uložena."
		u.render(presetsPage)
	}
}

func (u *ui) usePreset(remove bool) {
	i := u.selectedDataIndex(idPresetTable)
	if i < 0 || i >= len(u.c.Presets) {
		u.alert("Označte sestavu.")
		return
	}
	p := u.c.Presets[i]
	if !remove {
		u.c.Selected = liveCatalogIDs(u.c.Apps, p.IDs)
		u.category, u.filter, u.selectedOnly = "", "", false
		u.status = u.t("Načtená sestava „%s“: %d aplikací", p.Name, len(u.c.Selected))
		u.render(catalogPage)
		return
	}
	if !u.confirm(u.t("Smazat sestavu „%s“?", p.Name)) {
		return
	}
	next := u.c
	next.Presets = slices.Delete(slices.Clone(next.Presets), i, i+1)
	if u.save(next) {
		u.status = "Sestava smazána."
		u.render(presetsPage)
	}
}
