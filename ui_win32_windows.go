package main

import (
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi    = syscall.NewLazyDLL("gdi32.dll")
	comctl = syscall.NewLazyDLL("comctl32.dll")
	comdlg = syscall.NewLazyDLL("comdlg32.dll")

	createWindow = user32.NewProc("CreateWindowExW")
	defWindow    = user32.NewProc("DefWindowProcW")
	sendW        = user32.NewProc("SendMessageW")
	postW        = user32.NewProc("PostMessageW")
	setWindow    = user32.NewProc("SetWindowTextW")
	getWindow    = user32.NewProc("GetWindowTextW")
	getLength    = user32.NewProc("GetWindowTextLengthW")
	moveWindow   = user32.NewProc("MoveWindow")
	destroy      = user32.NewProc("DestroyWindow")
	enableWindow = user32.NewProc("EnableWindow")
	invalidate   = user32.NewProc("InvalidateRect")
	messageBox   = user32.NewProc("MessageBoxW")
)

const (
	wsVisible = 0x10000000
	wsChild   = 0x40000000
	wsTab     = 0x00010000
	wsVScroll = 0x00200000
	wsBorder  = 0x00800000
	wsEdge    = 0x00000200

	wmSize           = 5
	wmPaint          = 15
	wmClose          = 16
	wmDestroy        = 2
	wmMinMax         = 36
	wmCommand        = 273
	wmNotify         = 78
	wmSetFont        = 48
	wmStatic         = 312
	wmAppMessage     = 0x8001
	wmCatalogRefresh = 0x8002

	lvmFirst       = 0x1000
	lvmDeleteItem  = lvmFirst + 8
	lvmDeleteAll   = lvmFirst + 9
	lvmGetNext     = lvmFirst + 12
	lvmSetColWidth = lvmFirst + 30
	lvmGetItem     = lvmFirst + 75
	lvmSetItem     = lvmFirst + 76
	lvmInsertItem  = lvmFirst + 77
	lvmInsertCol   = lvmFirst + 97
	lvmSetState    = lvmFirst + 43
	lvmExtStyle    = lvmFirst + 54
	lvisSelected   = 2
	lvisCheckMask  = 0xF000
)

type rect struct{ left, top, right, bottom int32 }
type point struct{ x, y int32 }
type minMax struct{ reserved, maxSize, maxPos, minTrack, maxTrack point }
type message struct {
	window uintptr
	id     uint32
	wparam uintptr
	lparam uintptr
	at     uint32
	pt     point
	priv   uint32
}
type windowClass struct {
	size, style uint32
	proc        uintptr
	cls, wnd    int32
	instance    uintptr
	icon        uintptr
	cursor      uintptr
	background  uintptr
	menu, name  *uint16
	iconSm      uintptr
}
type paintStruct struct {
	dc          uintptr
	erase       int32
	box         rect
	restore     int32
	incremental int32
	reserved    [32]byte
}
type listColumn struct {
	mask, format, width int32
	text                *uint16
	length, subitem     int32
	image, order        int32
	min, def, ideal     int32
}
type listItem struct {
	mask             uint32
	item, sub        int32
	state, stateMask uint32
	text             *uint16
	length, image    int32
	param            uintptr
	indent, group    int32
	columns          uint32
	indices, formats uintptr
	groupIndex       int32
}
type notification struct {
	from, id uintptr
	code     int32
}
type listNotify struct {
	header                  notification
	item, sub               int32
	newState, oldState, chg uint32
	pt                      point
	param                   uintptr
}
type fileNameDialog struct {
	size          uint32
	owner         uintptr
	instance      uintptr
	filter        *uint16
	custom        *uint16
	maxCustom     uint32
	filterIndex   uint32
	file          *uint16
	maxFile       uint32
	fileTitle     *uint16
	maxFileTitle  uint32
	initialDir    *uint16
	title         *uint16
	flags         uint32
	fileOffset    uint16
	extOffset     uint16
	defaultExt    *uint16
	custData      uintptr
	hook          uintptr
	templateName  *uint16
	reserved      uintptr
	reservedValue uint32
	flagsEx       uint32
}

func ptr[T any](p *T) uintptr       { return uintptr(unsafe.Pointer(p)) }
func color(r, g, b uintptr) uintptr { return r | g<<8 | b<<16 }
func brush(c uintptr) uintptr {
	handle, _, _ := gdi.NewProc("CreateSolidBrush").Call(c)
	return handle
}

func widgetText(h uintptr) string {
	length, _, _ := getLength.Call(h)
	buffer := make([]uint16, length+1)
	getWindow.Call(h, uintptr(unsafe.Pointer(&buffer[0])), length+1)
	return syscall.UTF16ToString(buffer)
}

func textTo(h uintptr, s string) {
	p := utf16(strings.ReplaceAll(s, "\x00", ""))
	setWindow.Call(h, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}

func logControlText(text string) string {
	return strings.ReplaceAll(cleanOutput(strings.ReplaceAll(text, "\x00", "")), "\n", "\r\n")
}

func scrollLogEnd(h uintptr) {
	end, _, _ := getLength.Call(h)
	sendW.Call(h, 0xB1, end, end)
	sendW.Call(h, 0xB7, 0, 0)
}

func addLine(h uintptr, s string) {
	end, _, _ := getLength.Call(h)
	sendW.Call(h, 0xB1, end, end)
	p := utf16(logControlText(s) + "\r\n")
	sendW.Call(h, 0xC2, 0, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	scrollLogEnd(h)
	invalidate.Call(h, 0, 1)
}

func dialogBox(h uintptr, text, title string, flags uintptr) uintptr {
	body, caption := utf16(text), utf16(title)
	r, _, _ := messageBox.Call(h, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(caption)), flags)
	runtime.KeepAlive(body)
	runtime.KeepAlive(caption)
	return r
}

func chooseFile(h uintptr, save bool, pattern, ext, suggestion string) (string, error) {
	file := make([]uint16, 32768)
	encoded, err := syscall.UTF16FromString(suggestion)
	if err != nil {
		return "", err
	}
	copy(file, encoded)
	filter := make([]uint16, 0, 128)
	for _, field := range strings.Split(pattern, "|") {
		value, _ := syscall.UTF16FromString(field)
		filter = append(filter, value...)
	}
	filter = append(filter, 0)
	d := fileNameDialog{owner: h, filter: &filter[0], filterIndex: 1, file: &file[0],
		maxFile: uint32(len(file)), defaultExt: utf16(ext), flags: 0x80000 | 8 | 0x800}
	d.size = uint32(unsafe.Sizeof(d))
	proc := comdlg.NewProc("GetOpenFileNameW")
	if save {
		d.flags |= 2
		proc = comdlg.NewProc("GetSaveFileNameW")
	} else {
		d.flags |= 0x1000
	}
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&d)))
	runtime.KeepAlive(d)
	if ok == 0 {
		code, _, _ := comdlg.NewProc("CommDlgExtendedError").Call()
		if code != 0 {
			return "", fmt.Errorf("dialog souboru skončil s kódem 0x%X", code)
		}
		return "", nil
	}
	return syscall.UTF16ToString(file), nil
}

func availableArea() rect {
	var area rect
	user32.NewProc("SystemParametersInfoW").Call(48, 0, uintptr(unsafe.Pointer(&area)), 0)
	if area.right <= area.left || area.bottom <= area.top {
		return rect{0, 0, 1024, 768}
	}
	return area
}

func (u *ui) scale(n int) int { return (n*u.dpi + 48) / 96 }

func (u *ui) font(size, weight int) uintptr {
	face := utf16("Segoe UI")
	f, _, _ := gdi.NewProc("CreateFontW").Call(uintptr(-u.scale(size)), 0, 0, 0, uintptr(weight), 0, 0, 0,
		1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	runtime.KeepAlive(face)
	return f
}

func (u *ui) control(id int, class, title string, style, extra uintptr) uintptr {
	kind, caption := utf16(class), utf16(title)
	h, _, _ := createWindow.Call(extra, uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(caption)),
		wsChild|wsVisible|style, 0, 0, 0, 0, u.h, uintptr(id), u.instance, 0)
	runtime.KeepAlive(kind)
	runtime.KeepAlive(caption)
	if h != 0 {
		sendW.Call(h, wmSetFont, u.mainFont, 1)
		u.controls[id] = h
	}
	return h
}

func (u *ui) place(id, x, y, w, h int) {
	if ctrl := u.controls[id]; ctrl != 0 {
		moveWindow.Call(ctrl, uintptr(u.scale(x)), uintptr(u.scale(y)), uintptr(u.scale(max(1, w))), uintptr(u.scale(max(1, h))), 1)
	}
}

func (u *ui) label(id int, title string)    { u.control(id, "Static", u.t(title), 0, 0) }
func (u *ui) button(id int, title string)   { u.control(id, "Button", u.t(title), wsTab, 0) }
func (u *ui) checkbox(id int, title string) { u.control(id, "Button", u.t(title), wsTab|3, 0) }
func (u *ui) edit(id int, title string) {
	h := u.control(id, "Edit", title, wsTab|0x80, wsEdge)
	sendW.Call(h, 0xC5, 8192, 0)
}
func (u *ui) logBox(id int) {
	h := u.control(id, "Edit", "", wsTab|wsVScroll|4|0x40|0x800, wsEdge)
	sendW.Call(h, 0xC5, 3<<20, 0)
}
func (u *ui) combo(id int, values []string) {
	h := u.control(id, "ComboBox", "", wsTab|wsVScroll|3, 0)
	for _, value := range values {
		s := utf16(u.t(value))
		sendW.Call(h, 0x143, 0, uintptr(unsafe.Pointer(s)))
		runtime.KeepAlive(s)
	}
	sendW.Call(h, 0x14E, 0, 0)
}
func (u *ui) check(id int) bool {
	v, _, _ := sendW.Call(u.controls[id], 0xF0, 0, 0)
	return v == 1
}
func (u *ui) setCheck(id int, checked bool) {
	var v uintptr
	if checked {
		v = 1
	}
	sendW.Call(u.controls[id], 0xF1, v, 0)
}
func (u *ui) comboIndex(id int) int {
	v, _, _ := sendW.Call(u.controls[id], 0x147, 0, 0)
	return int(int32(v))
}
func (u *ui) setCombo(id, n int)       { sendW.Call(u.controls[id], 0x14E, uintptr(n), 0) }
func (u *ui) value(id int) string      { return strings.TrimSpace(widgetText(u.controls[id])) }
func (u *ui) set(id int, value string) { textTo(u.controls[id], value) }
func (u *ui) alert(s string)           { dialogBox(u.h, translatedError(u.lang(), s), "Kamdar Installer", 0x30) }
func (u *ui) confirm(s string) bool {
	return dialogBox(u.h, u.t(s), "Kamdar Installer", 4|0x100|0x20) == 6
}

func (u *ui) table(id int, columns []string, checks bool) {
	style := uintptr(1 | 8) // Report view with selection visible after focus changes.
	if !checks {
		style |= 4 // LVS_SINGLESEL for tables other than the catalog.
	}
	h := u.control(id, "SysListView32", "", wsTab|style, wsEdge)
	styles := uintptr(0x20 | 0x10000 | 0x4000)
	if checks {
		styles |= 4
	}
	sendW.Call(h, lvmExtStyle, styles, styles)
	for index, name := range columns {
		col := listColumn{mask: 2 | 4 | 8, width: 120, text: utf16(u.t(name)), subitem: int32(index)}
		sendW.Call(h, lvmInsertCol, uintptr(index), uintptr(unsafe.Pointer(&col)))
		runtime.KeepAlive(col)
	}
}

func (u *ui) row(id, index int, cols []string, checked bool) int {
	h := u.controls[id]
	if h == 0 || len(cols) == 0 {
		return -1
	}
	const lvifText, lvifParam = 1, 4
	first := listItem{mask: lvifText | lvifParam, item: int32(index), text: utf16(cols[0]), param: uintptr(index + 1)}
	inserted, _, _ := sendW.Call(h, lvmInsertItem, 0, uintptr(unsafe.Pointer(&first)))
	runtime.KeepAlive(first)
	actual := int32(inserted)
	if actual < 0 {
		return -1
	}
	for i, value := range cols[1:] {
		cell := listItem{mask: lvifText, item: actual, sub: int32(i + 1), text: utf16(value)}
		ok, _, _ := sendW.Call(h, lvmSetItem, 0, uintptr(unsafe.Pointer(&cell)))
		runtime.KeepAlive(cell)
		if ok == 0 {
			sendW.Call(h, lvmDeleteItem, uintptr(actual), 0)
			return -1
		}
	}
	if checked {
		// With LVS_EX_CHECKBOXES, LVM_INSERTITEM ignores the supplied check state.
		state := listItem{stateMask: lvisCheckMask, state: 0x2000}
		sendW.Call(h, lvmSetState, uintptr(actual), uintptr(unsafe.Pointer(&state)))
		runtime.KeepAlive(state)
	}
	return int(actual)
}

func (u *ui) selectRow(id, index int) {
	item := listItem{stateMask: lvisSelected | 1, state: lvisSelected | 1}
	sendW.Call(u.controls[id], lvmSetState, uintptr(index), uintptr(unsafe.Pointer(&item)))
	runtime.KeepAlive(item)
}

func (u *ui) dataIndex(id, row int) int {
	if row < 0 {
		return -1
	}
	item := listItem{mask: 4, item: int32(row)} // LVIF_PARAM
	ok, _, _ := sendW.Call(u.controls[id], lvmGetItem, 0, uintptr(unsafe.Pointer(&item)))
	if ok == 0 || item.param == 0 {
		return -1
	}
	return int(item.param - 1)
}

func (u *ui) selectedDataIndex(id int) int {
	r, _, _ := sendW.Call(u.controls[id], lvmGetNext, ^uintptr(0), lvisSelected)
	return u.dataIndex(id, int(int32(r)))
}

func (u *ui) setWidths(id int, widths ...int) {
	for i, w := range widths {
		sendW.Call(u.controls[id], lvmSetColWidth, uintptr(i), uintptr(u.scale(w)))
	}
}
