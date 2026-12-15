package main

import (
	"cmp"
	"runtime"
	"slices"
	"strings"
	"unsafe"
)

type tableSort struct {
	column int
	desc   bool
}

var catalogColumns = []string{"Aplikace", "Kategorie aplikace", "Popis", "Zdroj", "Stav"}
var updateColumns = []string{"Aplikace", "Instalovaná", "Dostupná", "Stav"}

func (u *ui) sortTable(column int) {
	order := &u.catalogSort
	columns := catalogColumns
	if u.page == updatesPage {
		order, columns = &u.updatesSort, updateColumns
	}
	if column < 0 || column >= len(columns) {
		return
	}
	if order.column == column {
		order.desc = !order.desc
	} else {
		*order = tableSort{column: column}
	}
	if u.page == catalogPage {
		u.refreshCatalog(true)
	} else {
		u.refreshTable()
	}
}

func (u *ui) applyTableSort(order tableSort, columns []string, updates bool) {
	h := u.controls[idTable]
	for i, name := range columns {
		title := u.t(name)
		if i == order.column {
			if order.desc {
				title += " ▼"
			} else {
				title += " ▲"
			}
		}
		column := listColumn{mask: 4, text: utf16(title)}
		sendW.Call(h, lvmFirst+96, uintptr(i), uintptr(unsafe.Pointer(&column))) // LVM_SETCOLUMNW
		runtime.KeepAlive(column)
	}
	slices.SortStableFunc(u.visible, func(a, b app) int {
		x, y := u.sortCell(a, order.column, updates), u.sortCell(b, order.column, updates)
		var relation int
		versions := updates && (order.column == 1 || order.column == 2)
		if versions {
			if x == "" || y == "" {
				// Unknown versions stay at the bottom in both directions.
				relation = cmp.Compare(len(y), len(x))
				if relation != 0 {
					return relation
				}
			} else {
				relation, _ = compareVersions(x, y)
			}
		}
		if relation == 0 {
			relation = u.compareLabels(x, y)
		}
		if relation != 0 && order.desc {
			return -relation
		}
		if relation == 0 {
			return u.compareLabels(a.Name, b.Name)
		}
		return relation
	})
}

func (u *ui) sortCell(a app, column int, updates bool) string {
	info := u.report.Items[a.ID]
	if updates {
		switch column {
		case 1:
			return info.Installed
		case 2:
			return info.Available
		case 3:
			return sortableState(info.State)
		}
	} else {
		switch column {
		case 1:
			return u.t(a.Category)
		case 2:
			return a.summary(u.lang())
		case 3:
			return u.t(sourceName(a.Kind))
		case 4:
			return sortableState(info.State)
		}
	}
	return a.Name
}

func sortableState(state string) string {
	switch state {
	case stateAvailable:
		return "1"
	case stateLatest:
		return "2"
	case stateInstalled:
		return "3"
	case stateLocked:
		return "4"
	case stateMissing:
		return "5"
	case stateUnknown:
		return "6"
	default:
		return "7"
	}
}

var compareWindowsLabels = kernel.NewProc("CompareStringEx")

func (u *ui) compareLabels(a, b string) int {
	name := "cs-CZ"
	if u.lang() == "en" {
		name = "en-US"
	}
	locale, left, right := utf16(name), utf16(a), utf16(b)
	r, _, _ := compareWindowsLabels.Call(uintptr(unsafe.Pointer(locale)), 1,
		uintptr(unsafe.Pointer(left)), ^uintptr(0), uintptr(unsafe.Pointer(right)), ^uintptr(0), 0, 0, 0)
	runtime.KeepAlive(locale)
	runtime.KeepAlive(left)
	runtime.KeepAlive(right)
	if r != 0 {
		return int(r) - 2
	}
	return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
}
