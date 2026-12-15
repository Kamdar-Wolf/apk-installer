package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

type listHitInfo struct {
	pt       point
	flags    uint32
	row, sub int32
	group    int32
}

func (u *ui) catalogDoubleClick(n *listNotify) {
	if u.busy || n.item < 0 {
		return
	}
	hit := listHitInfo{pt: n.pt}
	sendW.Call(u.controls[idTable], lvmFirst+18, 0, uintptr(unsafe.Pointer(&hit))) // LVM_HITTEST
	if hit.flags&8 != 0 {                                                          // LVHT_ONITEMSTATEICON
		return
	}
	index := u.dataIndex(idTable, int(n.item))
	if index >= 0 && index < len(u.visible) {
		u.prepareInstallation(applicationBatch{apps: []app{u.visible[index]}, locale: u.c.Locale, mode: install})
	}
}

func (u *ui) beginCatalogDrag(row int) {
	if u.busy {
		return
	}
	idx := u.dataIndex(idTable, row)
	if idx < 0 || idx >= len(u.visible) {
		return
	}
	appID := u.visible[idx].ID
	ids := u.markedIDs()
	if !slices.Contains(ids, appID) {
		ids = []string{appID}
	}
	u.draggedIDs = ids
	user32.NewProc("SetCapture").Call(u.h)
}

func (u *ui) dragCategoryIndex() int {
	group := u.controls[idGroup]
	if group == 0 {
		return -1
	}
	var p point
	user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&p)))
	user32.NewProc("ScreenToClient").Call(group, uintptr(unsafe.Pointer(&p)))
	var bounds rect
	user32.NewProc("GetClientRect").Call(group, uintptr(unsafe.Pointer(&bounds)))
	if p.x < 0 || p.y < 0 || p.x >= bounds.right || p.y >= bounds.bottom {
		return -1
	}
	at, _, _ := sendW.Call(group, 0x1A9, 0, uintptr(uint16(p.x))|uintptr(uint16(p.y))<<16) // LB_ITEMFROMPOINT
	i := int(at & 0xFFFF)
	if at>>16 != 0 || i <= 0 || i >= len(u.categories) {
		return -1
	}
	var item rect
	r, _, _ := sendW.Call(group, 0x198, uintptr(i), uintptr(unsafe.Pointer(&item))) // LB_GETITEMRECT
	if int32(r) < 0 || p.y < item.top || p.y >= item.bottom {
		return -1
	}
	return i
}

func (u *ui) paintCatalogDrag() {
	index := u.dragCategoryIndex()
	if index < 0 {
		index = slices.Index(u.categories[1:], u.category) + 1
	}
	sendW.Call(u.controls[idGroup], 0x186, uintptr(index), 0)
}

func (u *ui) finishCatalogDrag(drop bool) {
	ids := u.draggedIDs
	if len(ids) == 0 {
		return
	}
	u.draggedIDs = nil
	index := -1
	if drop {
		index = u.dragCategoryIndex()
	}
	user32.NewProc("ReleaseCapture").Call()
	original := slices.Index(u.categories[1:], u.category) + 1
	sendW.Call(u.controls[idGroup], 0x186, uintptr(original), 0)
	if index > 0 && !u.busy {
		u.moveMarked(ids, u.categories[index])
	}
}

func (u *ui) acceptInstallerDrop(handle uintptr) {
	query := shell.NewProc("DragQueryFileW")
	defer shell.NewProc("DragFinish").Call(handle)
	if u.busy || u.packaged != nil {
		return
	}
	count, _, _ := query.Call(handle, 0xFFFFFFFF, 0, 0)
	var paths []string
	for i := uintptr(0); i < count; i++ {
		length, _, _ := query.Call(handle, i, 0, 0)
		if length == 0 || length >= 32767 {
			continue
		}
		buf := make([]uint16, length+1)
		query.Call(handle, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		path := syscall.UTF16ToString(buf)
		info, err := os.Lstat(path)
		if err != nil || isLink(info) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(path))
		if info.IsDir() || (info.Mode().IsRegular() && (ext == ".exe" || ext == ".msi")) {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		u.alert("Přetáhněte soubor EXE, MSI nebo přenosnou složku.")
		return
	}
	u.droppedPaths = paths
	u.nextDropped()
}

func (u *ui) nextDropped() bool {
	if len(u.droppedPaths) == 0 {
		return false
	}
	path := u.droppedPaths[0]
	u.droppedPaths = u.droppedPaths[1:]
	info, err := os.Lstat(path)
	if err != nil || isLink(info) {
		u.droppedPaths = nil
		u.alert("Zdrojový soubor nebo složka se změnily.")
		return false
	}
	name := filepath.Base(path)
	category := u.category
	if category == "" {
		category = "Vlastní"
	}
	draft := app{Name: name, Kind: localKind, Location: path, Category: category, Track: true}
	if info.IsDir() {
		draft.Kind, draft.Location, draft.Track = portableKind, "", false
		draft.Portable = &portableApp{Folder: extra{Source: path, Directory: true}}
	} else {
		draft.Name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	u.openEditor(&draft)
	u.dropEditor = u.editorGeneration
	return true
}
