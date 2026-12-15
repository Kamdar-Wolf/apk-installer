package main

import (
	"runtime"
	"slices"
	"sort"
	"strings"
	"unsafe"
)

func (u *ui) renderCatalog() {
	u.edit(idFilter, u.filter)
	hint := utf16(u.t("Hledat název, popis nebo ID…"))
	sendW.Call(u.controls[idFilter], 0x1501, 1, uintptr(unsafe.Pointer(hint)))
	runtime.KeepAlive(hint)
	u.checkbox(idSelectedOnly, "Jen vybrané")
	u.setCheck(idSelectedOnly, u.selectedOnly)
	u.categories = []string{"Všechny kategorie"}
	counts := make(map[string]int)
	for _, a := range u.c.Apps {
		if counts[a.Category] == 0 {
			u.categories = append(u.categories, a.Category)
		}
		counts[a.Category]++
	}
	sort.Slice(u.categories[1:], func(i, j int) bool {
		return strings.ToLower(u.t(u.categories[i+1])) < strings.ToLower(u.t(u.categories[j+1]))
	})
	u.label(idCategoryHeading, "Kategorie")
	group := u.control(idGroup, "ListBox", "", wsTab|wsVScroll|1|0x100, wsEdge)
	for _, name := range u.categories {
		label := utf16(u.t(name))
		sendW.Call(group, 0x180, 0, uintptr(unsafe.Pointer(label))) // LB_ADDSTRING
		runtime.KeepAlive(label)
	}
	index := slices.Index(u.categories[1:], u.category) + 1
	if index == 0 {
		u.category = ""
	}
	sendW.Call(group, 0x186, uintptr(index), 0)       // LB_SETCURSEL
	sendW.Call(group, 0x1A0, 0, uintptr(u.scale(24))) // LB_SETITEMHEIGHT
	u.table(idTable, catalogColumns, true)
	u.button(idAll, "Zaškrtnout označené")
	u.button(idUncheckMarked, "Odškrtnout označené")
	u.button(idNone, "Zrušit všechna zaškrtnutí")
	u.button(idPresets, "Instalační sestavy")
	u.button(idUndo, "Vrátit změnu")
	u.button(idAdd, "Přidat aplikaci")
	u.button(idEdit, "Upravit")
	u.button(idDelete, "Odebrat z katalogu")
	u.button(idInstall, "Nainstalovat výběr")
	u.button(idBundle, "Vytvořit balíček EXE")
	u.refreshCatalog(false)
}

func (u *ui) layoutCatalog(y int) {
	w, h := u.width, u.height
	sidebar := min(204, max(180, w/5))
	main := 30 + sidebar
	u.place(idCategoryHeading, 21, y+5, sidebar, 23)
	u.place(idGroup, 20, y+39, sidebar, h-y-190)
	u.place(idFilter, main, y, w-main-155, 29)
	u.place(idSelectedOnly, w-143, y, 123, 29)
	u.place(idTable, main, y+39, w-main-20, h-y-190)
	usable := w - main - 41 // Table frame and the vertical scroll bar.
	name, category, source, status := usable*24/100, usable*21/100, max(53, usable*10/100), max(51, usable*11/100)
	u.setWidths(idTable, name, category, usable-name-category-source-status, source, status)
	u.place(idAll, 20, h-138, 161, 30)
	u.place(idUncheckMarked, 189, h-138, 163, 30)
	u.place(idNone, 360, h-138, 183, 30)
	u.place(idPresets, w-176, h-138, 156, 30)
	u.place(idAdd, 20, h-103, 134, 30)
	u.place(idEdit, 162, h-103, 96, 30)
	u.place(idDelete, 266, h-103, 151, 30)
	u.place(idUndo, w-156, h-103, 136, 30)
	u.place(idInstall, w-389, h-67, 170, 34)
	u.place(idBundle, w-207, h-67, 187, 34)
}

func (u *ui) refreshCatalog(toTop bool) {
	h := u.controls[idTable]
	if h == 0 {
		return
	}
	top, _, _ := sendW.Call(h, lvmFirst+39, 0, 0) // LVM_GETTOPINDEX
	var marked []string
	if !u.filling {
		marked = u.markedIDs()
	}
	prior := u.filling
	u.filling = true
	sendW.Call(h, 11, 0, 0)
	sendW.Call(h, lvmDeleteAll, 0, 0)
	u.visible = nil
	query := strings.ToLower(u.filter)
	for _, a := range u.c.Apps {
		if (u.category != "" && a.Category != u.category) ||
			(u.selectedOnly && !slices.Contains(u.c.Selected, a.ID)) {
			continue
		}
		haystack := a.Name + " " + a.Category + " " + u.t(a.Category) + " " + a.Package + " " + a.summary("cs") + " " + a.summary("en")
		if strings.Contains(strings.ToLower(haystack), query) {
			u.visible = append(u.visible, a)
		}
	}
	u.applyTableSort(u.catalogSort, catalogColumns, false)
	for i, a := range u.visible {
		state := u.report.Items[a.ID].State
		if state == "" {
			state = "—"
		}
		row := u.row(idTable, i, []string{a.Name, u.t(a.Category), a.summary(u.lang()), u.t(sourceName(a.Kind)), u.t(state)}, slices.Contains(u.c.Selected, a.ID))
		if row >= 0 && slices.Contains(marked, a.ID) {
			item := listItem{stateMask: lvisSelected, state: lvisSelected}
			sendW.Call(h, lvmSetState, uintptr(row), uintptr(unsafe.Pointer(&item)))
			runtime.KeepAlive(item)
		}
	}
	if !toTop && int(top) > 0 && len(u.visible) > 0 {
		// Scroll by a whole number of rows, keeping the previous top row visible.
		var row rect
		if ok, _, _ := sendW.Call(h, lvmFirst+14, 0, uintptr(unsafe.Pointer(&row))); ok != 0 {
			sendW.Call(h, lvmFirst+20, 0, uintptr(min(int(top), len(u.visible)-1)*int(row.bottom-row.top)))
		}
	}
	sendW.Call(h, 11, 1, 0)
	invalidate.Call(h, 0, 1)
	u.filling = prior
	u.footer()
}

func (u *ui) onCatalogCheck(n *listNotify) {
	const (
		lvifState = 8
		checked   = 0x2000
		unchecked = 0x1000
	)
	if n.chg&lvifState == 0 || n.newState&lvisCheckMask == n.oldState&lvisCheckMask {
		return
	}
	index := u.dataIndex(idTable, int(n.item))
	if index < 0 || index >= len(u.visible) {
		return
	}
	state := n.newState & lvisCheckMask
	if state != checked && state != unchecked {
		return
	}
	if u.busy {
		postW.Call(u.h, wmCatalogRefresh, 0, 0)
		return
	}
	u.c.Selected = updateCatalogChecks(u.c.Selected, []string{u.visible[index].ID}, state == checked)
	u.status = ""
	u.footer()
	if u.selectedOnly && state == unchecked {
		postW.Call(u.h, wmCatalogRefresh, 0, 0)
	}
}
