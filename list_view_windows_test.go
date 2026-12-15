package main

import (
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func newListTestUI(t *testing.T) *ui {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	init := [2]uint32{8, 1}
	comctl.NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&init)))
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	class := utf16("Static")
	parent, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), 0,
		0x80000000, 0, 0, 850, 600, 0, 0, instance, 0)
	runtime.KeepAlive(class)
	if parent == 0 {
		t.Fatalf("create test parent: %v", err)
	}
	t.Cleanup(func() { destroy.Call(parent) })
	return &ui{h: parent, instance: instance, controls: map[int]uintptr{}, dpi: 96}
}

func listTestText(h uintptr, row, col int) string {
	var buffer [512]uint16
	item := listItem{sub: int32(col), text: &buffer[0], length: int32(len(buffer))}
	sendW.Call(h, lvmFirst+115, uintptr(row), uintptr(unsafe.Pointer(&item))) // LVM_GETITEMTEXTW
	runtime.KeepAlive(item)
	return syscall.UTF16ToString(buffer[:])
}

func TestListViewKeepsColumnsAndIdentity(t *testing.T) {
	u := newListTestUI(t)
	u.table(idTable, []string{"Name", "Category", "Description"}, true)
	list := u.controls[idTable]
	if list == 0 {
		t.Fatal("list view creation failed")
	}
	rows := [][]string{
		{"Zulu", "First category", "First description"},
		{"Alpha", "Second category", "Second description"},
		{"Middle", "Third category", "Third description"},
	}
	for i, cells := range rows {
		if got := u.row(idTable, i, cells, i == 1); got != i {
			t.Fatalf("row %d inserted at %d", i, got)
		}
	}
	for i, cells := range rows {
		for j, want := range cells {
			if got := listTestText(list, i, j); got != want {
				t.Errorf("row %d column %d: got %q, want %q", i, j, got, want)
			}
		}
		if got := u.dataIndex(idTable, i); got != i {
			t.Errorf("row %d maps to %d", i, got)
		}
		state, _, _ := sendW.Call(list, lvmFirst+44, uintptr(i), lvisCheckMask) // LVM_GETITEMSTATE
		if (state == 0x2000) != (i == 1) {
			t.Errorf("row %d has unexpected checkbox state %#x", i, state)
		}
	}
	u.selectRow(idTable, 1)
	if got := u.selectedDataIndex(idTable); got != 1 {
		t.Errorf("selected index = %d, want 1", got)
	}
}

func TestCatalogShowsDescriptionsAndSidebarFilters(t *testing.T) {
	for _, lang := range []string{"cs", "en"} {
		t.Run(lang, func(t *testing.T) {
			u := newListTestUI(t)
			u.page = catalogPage
			u.c = config{Language: lang, Apps: defaultCatalog()}
			u.renderCatalog()
			list := u.controls[idTable]
			if n, _, _ := sendW.Call(list, lvmFirst+4, 0, 0); int(n) != len(u.c.Apps) {
				t.Fatalf("list view has %d rows, want %d", n, len(u.c.Apps))
			}
			for i, a := range u.visible {
				for col, want := range []string{a.Name, u.t(a.Category), a.summary(lang)} {
					if got := listTestText(list, i, col); strings.TrimSpace(got) == "" || got != want {
						t.Errorf("%s column %d: got %q, want %q", a.Name, col, got, want)
					}
				}
			}
			for i, category := range u.categories {
				if category == "Média" {
					sendW.Call(u.controls[idGroup], 0x186, uintptr(i), 0)
					u.onCommand(idGroup, 1)
					if len(u.visible) == 0 || len(u.visible) >= len(u.c.Apps) {
						t.Fatalf("filter returned %d rows", len(u.visible))
					}
					for _, a := range u.visible {
						if a.Category != category {
							t.Errorf("unexpected category after sidebar selection: %q", a.Category)
						}
					}
					return
				}
			}
			t.Fatal("Média missing from the sidebar")
		})
	}
}

func TestCatalogMarksMultipleRowsWithoutCheckingThem(t *testing.T) {
	u := newListTestUI(t)
	u.page = catalogPage
	u.c = config{Apps: defaultCatalog()}
	u.renderCatalog()
	if len(u.markedIDs()) != 0 || len(u.c.Selected) != 0 {
		t.Fatal("catalog starts with a selection")
	}
	u.selectRow(idTable, 1)
	u.selectRow(idTable, 3)
	ids := u.markedIDs()
	if len(ids) != 2 || len(u.c.Selected) != 0 {
		t.Fatalf("marked=%v checked=%v", ids, u.c.Selected)
	}
	u.changeMarkedChecks(true)
	if len(u.c.Selected) != 2 || len(u.markedIDs()) != 2 {
		t.Fatalf("marked=%v checked=%v", u.markedIDs(), u.c.Selected)
	}
}

func TestLogAppendsMultilineTextInOrder(t *testing.T) {
	u := newListTestUI(t)
	u.logBox(idLogBox)
	u.set(idLogBox, logControlText("an existing entry\n"))
	addLine(u.controls[idLogBox], "first\r\nsecond\rthird")
	addLine(u.controls[idLogBox], "last")
	got := widgetText(u.controls[idLogBox])
	if got != "an existing entry\r\nfirst\r\nsecond\r\nthird\r\nlast\r\n" {
		t.Errorf("log = %q", got)
	}
}

func TestEditorSwitchFromWebToWinGetAcceptsDeepL(t *testing.T) {
	u := newListTestUI(t)
	u.openEditor(nil)
	u.setCombo(idKind, 0)
	u.switchKind()
	u.set(idName, "DeepL")
	u.set(idSource, "DeepL.DeepL")
	a := u.readForm()
	a.ID = "u.DeepL"
	if err := validateApp(a, false); err != nil {
		t.Fatalf("valid WinGet ID was rejected: %v", err)
	}
	if a.Package != "DeepL.DeepL" || a.Type != "" || a.Latest {
		t.Fatalf("invalid WinGet draft: %+v", a)
	}
}

func TestUpdatesSortByStatusKeepsSelectedApp(t *testing.T) {
	u := newListTestUI(t)
	u.page = updatesPage
	u.c.Apps = []app{
		{ID: "u.A", Name: "Alpha", Track: true},
		{ID: "u.B", Name: "Beta", Track: true},
	}
	u.report.Items = map[string]inventoryItem{
		"u.A": {State: stateMissing},
		"u.B": {State: stateAvailable, Installed: "1.9", Available: "1.10"},
	}
	u.table(idTable, updateColumns, false)
	u.refreshTable()
	u.selectRow(idTable, 0)
	n := listNotify{header: notification{id: idTable, code: -108}, sub: 3}
	u.onNotify(&n.header, uintptr(unsafe.Pointer(&n)))
	if got := listTestText(u.controls[idTable], 0, 0); got != "Beta" {
		t.Fatalf("first row after sort = %q", got)
	}
	if got := u.current(idTable); got == nil || got.ID != "u.A" {
		t.Fatalf("selected app changed to %+v", got)
	}
	u.onNotify(&n.header, uintptr(unsafe.Pointer(&n)))
	if got := listTestText(u.controls[idTable], 0, 0); got != "Alpha" {
		t.Fatalf("first row after reversed sort = %q", got)
	}
}
