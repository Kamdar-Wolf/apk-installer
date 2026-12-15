package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"
)

const (
	idCatalog = iota + 100
	idUpdates
	idSettings
	idLog
	idHelp
	idFooter
	idFilter
	idGroup
	idCategoryHeading
	idTable
	idAll
	idUncheckMarked
	idUndo
	idPresets
	idPresetTitle
	idPresetHint
	idPresetTable
	idPresetLabel
	idPresetName
	idPresetSave
	idPresetLoad
	idPresetDelete
	idRetryFailed
	idNone
	idAdd
	idEdit
	idDelete
	idInstall
	idBundle
	idCheck
	idUpdate
	idUninstall
	idWatch
	idShow
	idSettingsTitle
	idLocaleLabel
	idLocale
	idScheduleLabel
	idSchedule
	idSaveSettings
	idExport
	idImport
	idOpenApps
	idOpenLogs
	idSettingsTip
	idLogBox
	idStop
	idProgress
	idRun
	idBack
	idFormTitle
	idKindLabel
	idKind
	idNameLabel
	idName
	idCategoryLabel
	idCategory
	idSourceLabel
	idSource
	idBrowse
	idPortableBrowse
	idPortableTargetLabel
	idPortableTarget
	idPortableOverwrite
	idPortableShortcut
	idPortableEntryLabel
	idPortableEntry
	idPortablePickEntry
	idFind
	idTypeLabel
	idType
	idHashLabel
	idHash
	idCalc
	idSignerLabel
	idSigner
	idDetectLabel
	idDetect
	idVersionLabel
	idVersion
	idArgsLabel
	idArgs
	idTrack
	idSaveApp
	idWebMode
	idWebInfo
	idWebRefresh
	idWebInteractive
	idEditorHint
	idSearchTerm
	idSearch
	idSearchTable
	idUse
	idSearchHint
	idPackLabel
	idPackName
	idFreeze
	idPackTip
	idSavePack
	idHelpText
	idWebLatest
	idHelpFull
	idOpenData
	idAppInstaller
	idCZ
	idEN
	idSelectedOnly
	idDetails
	idFiles
	idDetailsHeading
	idDescLabel
	idDesc
	idDescENLabel
	idDescEN
	idUseDetails
	idExtraRootLabel
	idExtraRoot
	idExtraRootBrowse
	idExtraRegLabel
	idExtraReg
	idExtraRootHint
	idExtrasTable
	idExtraAddFile
	idExtraAddFolder
	idExtraEdit
	idExtraDelete
	idExtraUseList
	idExtraSourceLabel
	idExtraSource
	idExtraBrowse
	idExtraTargetLabel
	idExtraTarget
	idExtraHint
	idExtraOverwrite
	idExtraSave
	idPackPrivacy
	idSignSettings
	idSignThumbLabel
	idSignThumb
	idSignToolLabel
	idSignTool
	idSignBrowse
	idSignTimeLabel
	idSignTime
	idSignHint
	idSignSave
	idPackSign
)

const (
	catalogPage   = "catalog"
	updatesPage   = "updates"
	settingsPage  = "settings"
	logPage       = "log"
	editorPage    = "editor"
	searchPage    = "search"
	packPage      = "pack"
	helpPage      = "help"
	detailsPage   = "details"
	extrasPage    = "extras"
	extraEditPage = "extraEdit"
	signingPage   = "signing"
	presetsPage   = "presets"
)

var activeUI *ui

type ui struct {
	h, instance, mainFont, titleFont, headerBrush, bg uintptr
	dpi, width, height                                int
	exe, dir, page, status                            string
	c                                                 config
	report                                            report
	packaged                                          *openedBundle
	controls                                          map[int]uintptr
	visible                                           []app
	searchResults                                     []app
	categories                                        []string
	filter, category, updateFilter, editID            string
	logText                                           strings.Builder
	busy, filling, selectedOnly                       bool
	progress, total                                   int
	cancel                                            context.CancelFunc
	events                                            chan func()
	form                                              app
	installerAdvanced                                 bool
	editorGeneration                                  uint64
	extraOriginal                                     app
	extraDraft                                        extra
	extraIndex                                        int
	catalogUndo                                       []catalogSnapshot
	draggedIDs                                        []string
	droppedPaths                                      []string
	dropEditor                                        uint64
	retryBatch                                        *applicationBatch
	packageLang                                       string
	catalogSort, updatesSort                          tableSort
}

func (u *ui) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	activeUI = u
	u.dpi = 96
	user32.NewProc("SetProcessDPIAware").Call()
	proc := user32.NewProc("GetDpiForSystem")
	if proc.Find() == nil {
		dpi, _, _ := proc.Call()
		if dpi >= 96 && dpi <= 384 {
			u.dpi = int(dpi)
		}
	}
	init := [2]uint32{8, 1 | 0x20}
	comctl.NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&init)))
	u.instance, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	u.controls = map[int]uintptr{}
	u.events = make(chan func(), 160)
	u.page = catalogPage
	u.mainFont = u.font(16, 400)
	u.titleFont = u.font(27, 600)
	u.headerBrush = brush(color(22, 38, 57))
	u.bg = brush(color(245, 248, 251))
	name := utf16("KamdarInstallerWindow")
	arrow, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	icon, _, _ := user32.NewProc("LoadIconW").Call(u.instance, 1)
	if icon == 0 {
		icon, _, _ = user32.NewProc("LoadIconW").Call(0, 32512)
	}
	wc := windowClass{style: 3, proc: winProcAddress, instance: u.instance,
		icon: icon, cursor: arrow, background: u.bg, name: name, iconSm: icon}
	wc.size = uint32(unsafe.Sizeof(wc))
	if ok, _, e := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc))); ok == 0 {
		dialogBox(0, "Nelze otevřít okno. "+e.Error(), "Kamdar Installer", 0x10)
		return
	}
	area := availableArea()
	w, h := min(u.scale(1080), int(area.right-area.left)-20), min(u.scale(770), int(area.bottom-area.top)-20)
	if u.packaged != nil {
		u.page = logPage
		w, h = min(w, u.scale(900)), min(h, u.scale(630))
	}
	x, y := int(area.left)+(int(area.right-area.left)-w)/2, int(area.top)+(int(area.bottom-area.top)-h)/2
	title := utf16("Kamdar Installer")
	u.h, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)),
		0x00CF0000|0x02000000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, u.instance, 0)
	runtime.KeepAlive(wc)
	runtime.KeepAlive(title)
	if u.h == 0 {
		dialogBox(0, "Windows nevytvořil okno aplikace.", "Kamdar Installer", 0x10)
		return
	}
	defer func() {
		for _, handle := range []uintptr{u.titleFont, u.mainFont, u.headerBrush, u.bg} {
			gdi.NewProc("DeleteObject").Call(handle)
		}
	}()
	if u.packaged == nil {
		shell.NewProc("DragAcceptFiles").Call(u.h, 1)
	}
	u.readSize()
	u.render(u.page)
	user32.NewProc("ShowWindow").Call(u.h, 5)
	user32.NewProc("UpdateWindow").Call(u.h)
	if u.packaged != nil {
		u.appendLog(u.t("Balíček: ") + u.packaged.manifest.Label)
		for _, a := range u.packaged.manifest.Apps {
			u.appendLog("  • " + a.Name)
		}
		u.runPackage()
	}
	var msg message
	for {
		r, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if msg.id == 0x100 && msg.wparam == 0x1B && len(u.draggedIDs) != 0 {
			u.finishCatalogDrag(false)
			continue
		}
		if msg.id == 0x100 && u.page == catalogPage && msg.window != u.controls[idFilter] {
			ctrl, _, _ := user32.NewProc("GetKeyState").Call(0x11)
			if msg.wparam == 0x2E || (ctrl&0x8000 != 0 && (msg.wparam == 0x41 || msg.wparam == 0x5A)) {
				u.catalogKey(uint16(msg.wparam))
				continue
			}
		}
		if r, _, _ := user32.NewProc("IsDialogMessageW").Call(u.h, uintptr(unsafe.Pointer(&msg))); r == 0 {
			user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
			user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

var winProcAddress = callbackWinProc()

func callbackWinProc() uintptr {
	return makeCallback(windowProc)
}

func windowProc(h uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	u := activeUI
	if u != nil && u.h == h {
		switch msg {
		case wmSize:
			u.readSize()
			u.layout()
			return 0
		case wmMinMax:
			p := (*minMax)(unsafe.Pointer(lparam))
			p.minTrack.x, p.minTrack.y = int32(u.scale(760)), int32(u.scale(580))
			return 0
		case wmPaint:
			u.paint()
			return 0
		case wmStatic:
			if lparam == u.controls[idLogBox] || lparam == u.controls[idHelpText] {
				// A transparent read-only Edit background leaves old glyphs
				// behind when Windows scrolls the live installation log.
				gdi.NewProc("SetBkMode").Call(wparam, 2)
				gdi.NewProc("SetBkColor").Call(wparam, color(245, 248, 251))
			} else {
				gdi.NewProc("SetBkMode").Call(wparam, 1)
			}
			gdi.NewProc("SetTextColor").Call(wparam, color(33, 54, 72))
			return u.bg
		case 0x0233: // WM_DROPFILES
			u.acceptInstallerDrop(wparam)
			return 0
		case 0x0200: // WM_MOUSEMOVE
			if len(u.draggedIDs) != 0 {
				u.paintCatalogDrag()
				return 0
			}
		case 0x0202: // WM_LBUTTONUP
			if len(u.draggedIDs) != 0 {
				u.finishCatalogDrag(true)
				return 0
			}
		case 0x001F, 0x0215: // WM_CANCELMODE, WM_CAPTURECHANGED
			u.finishCatalogDrag(false)
		case wmCommand:
			u.onCommand(int(wparam&0xFFFF), int(wparam>>16)&0xFFFF)
			return 0
		case wmNotify:
			n := (*notification)(unsafe.Pointer(lparam))
			if !u.filling {
				u.onNotify(n, lparam)
			}
			return 0
		case wmCatalogRefresh:
			if u.page == catalogPage {
				u.refreshCatalog(false)
			}
			return 0
		case wmAppMessage:
			for {
				select {
				case event := <-u.events:
					event()
				default:
					return 0
				}
			}
		case wmClose:
			if u.busy {
				u.alert("Probíhá úloha. Počkejte na její dokončení nebo zastavte frontu v protokolu.")
				return 0
			}
		case wmDestroy:
			user32.NewProc("PostQuitMessage").Call(0)
			return 0
		}
	}
	r, _, _ := defWindow.Call(h, uintptr(msg), wparam, lparam)
	return r
}

func (u *ui) readSize() {
	var r rect
	user32.NewProc("GetClientRect").Call(u.h, uintptr(unsafe.Pointer(&r)))
	u.width, u.height = int(r.right)*96/u.dpi, int(r.bottom)*96/u.dpi
}

func (u *ui) paint() {
	var p paintStruct
	dc, _, _ := user32.NewProc("BeginPaint").Call(u.h, uintptr(unsafe.Pointer(&p)))
	if dc == 0 {
		return
	}
	r := rect{0, 0, int32(u.scale(u.width + 1)), int32(u.scale(78))}
	user32.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&r)), u.headerBrush)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	gdi.NewProc("SetTextColor").Call(dc, color(255, 255, 255))
	prev, _, _ := gdi.NewProc("SelectObject").Call(dc, u.titleFont)
	r = rect{int32(u.scale(24)), int32(u.scale(13)), r.right - int32(u.scale(145)), int32(u.scale(46))}
	u.draw(dc, &r, "Kamdar Installer")
	gdi.NewProc("SelectObject").Call(dc, u.mainFont)
	gdi.NewProc("SetTextColor").Call(dc, color(189, 213, 230))
	subtitle := u.t("Hromadná instalace a aktualizace aplikací pro Windows")
	if u.packaged != nil {
		subtitle = u.t("Instalační balíček") + "  •  " + u.packaged.manifest.Label
	}
	r.top, r.bottom = int32(u.scale(49)), int32(u.scale(72))
	u.draw(dc, &r, subtitle)
	gdi.NewProc("SelectObject").Call(dc, prev)
	user32.NewProc("EndPaint").Call(u.h, uintptr(unsafe.Pointer(&p)))
}

func (u *ui) draw(dc uintptr, r *rect, s string) {
	v := utf16(s)
	user32.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(v)), ^uintptr(0), uintptr(unsafe.Pointer(r)), 0x20|0x8000|0x800)
	runtime.KeepAlive(v)
}

func (u *ui) reset() {
	u.filling = true
	for _, h := range u.controls {
		destroy.Call(h)
	}
	u.controls = map[int]uintptr{}
}

func (u *ui) render(page string) {
	u.reset()
	u.page = page
	u.button(idCZ, "CZ")
	u.button(idEN, "EN")
	if u.packaged == nil {
		u.button(idCatalog, "Katalog")
		u.button(idUpdates, "Aktualizace")
		u.button(idSettings, "Nastavení")
		u.button(idLog, "Protokol")
		u.button(idHelp, "Nápověda")
		nav := map[string]int{catalogPage: idCatalog, updatesPage: idUpdates, settingsPage: idSettings, logPage: idLog, helpPage: idHelp}
		if id := nav[page]; id != 0 {
			enableWindow.Call(u.controls[id], 0)
		}
	}
	u.label(idFooter, "")
	switch page {
	case catalogPage:
		u.renderCatalog()
	case updatesPage:
		u.combo(idShow, []string{"Všechny sledované aplikace", "Dostupné aktualizace", "Nainstalované aplikace", "Neověřené aplikace"})
		if i := slices.Index([]string{"", "available", "installed", "unknown"}, u.updateFilter); i >= 0 {
			u.setCombo(idShow, i)
		}
		u.button(idCheck, "Zkontrolovat")
		u.button(idUpdate, "Aktualizovat dostupné")
		u.button(idUninstall, "Odinstalovat WinGet")
		u.button(idWatch, "Upravit sledování")
		u.table(idTable, updateColumns, false)
		u.refreshTable()
	case settingsPage:
		u.label(idSettingsTitle, "Jazyk instalací a kontrola na pozadí")
		u.label(idLocaleLabel, "Preferovaný jazyk WinGet (např. cs-CZ)")
		u.edit(idLocale, u.c.Locale)
		u.label(idScheduleLabel, "Plán kontroly a aktualizace")
		u.combo(idSchedule, []string{"Vypnuto", "Kontrolovat při přihlášení a denně", "Kontrolovat a instalovat dostupné aktualizace"})
		u.setCombo(idSchedule, slices.Index([]string{"", "check", "update"}, u.c.Schedule))
		u.button(idSaveSettings, "Uložit nastavení")
		u.button(idExport, "Exportovat profil")
		u.button(idImport, "Importovat profil")
		u.button(idOpenApps, "Aplikace ve Windows")
		u.button(idOpenLogs, "Otevřít složku protokolů")
		u.button(idAppInstaller, "Získat App Installer")
		u.button(idSignSettings, "Podpis balíčků")
		u.button(idOpenData, "Otevřít složku instalátoru")
		u.label(idSettingsTip, "Prázdný jazyk ponechá výběr varianty na WinGetu. Naplánované úlohy používají váš účet a vyžadují přihlášení. Výsledek najdete v Aktualizacích a v protokolech. Vlastní zdroje verzí potřebují HTTPS, SHA-256 a ověřitelný podpis.")
	case signingPage:
		u.renderSigning()
	case presetsPage:
		u.renderPresets()
	case logPage:
		u.logBox(idLogBox)
		u.set(idLogBox, logControlText(u.logText.String()))
		scrollLogEnd(u.controls[idLogBox])
		u.control(idProgress, "msctls_progress32", "", 0, 0)
		u.button(idStop, "Zastavit frontu")
		u.button(idRetryFailed, "Zopakovat neúspěšné")
		if u.packaged != nil {
			u.button(idRun, "Spustit znovu")
		} else {
			u.button(idOpenLogs, "Složka protokolů")
		}
		u.updateProgress()
	case editorPage:
		u.renderEditor()
	case detailsPage:
		u.renderDetails()
	case extrasPage:
		u.renderExtras()
	case extraEditPage:
		u.renderExtraEdit()
	case searchPage:
		u.edit(idSearchTerm, u.form.Name)
		u.button(idSearch, "Vyhledat ve WinGet")
		u.button(idUse, "Použít vybranou aplikaci")
		u.button(idBack, "Zpět")
		u.label(idSearchHint, "Výsledky pocházejí z komunitního katalogu Windows Package Manager.")
		u.table(idSearchTable, []string{"Aplikace", "ID ve WinGetu"}, false)
		u.refreshSearch()
	case packPage:
		u.label(idPackLabel, "Název instalačního balíčku")
		u.edit(idPackName, u.t("Moje aplikace"))
		u.checkbox(idFreeze, "Přibalit také vlastní instalátory z HTTPS a zdrojů verzí")
		u.label(idPackTip, "Místní instalátory a vlastní soubory se vkládají vždy. Záznamy WinGet se stahují při spuštění balíčku a potřebují internet a App Installer. Vlastní webové instalátory lze přibalit ve verzi dostupné při exportu.")
		u.label(idPackPrivacy, "Vlastní soubory včetně licenčních klíčů může příjemce z výsledného EXE přečíst.")
		if u.c.Signing != nil {
			u.label(idPackSign, "Výsledný EXE se podepíše nastaveným certifikátem.")
		} else {
			u.label(idPackSign, "Výsledný EXE bude bez podpisu. Podepisování lze zapnout v Nastavení.")
		}
		u.button(idSavePack, "Uložit a vytvořit EXE")
		u.button(idBack, "Zpět")
	case helpPage:
		u.button(idHelpFull, "Otevřít úplnou nápovědu")
		u.logBox(idHelpText)
		u.set(idHelpText, logControlText(u.help()))
	}
	u.layout()
	u.filling = false
	u.footer()
	u.toggleJobButtons()
	invalidate.Call(u.h, 0, 1)
}

func (u *ui) layout() {
	if u.width == 0 {
		return
	}
	w, h := u.width, u.height
	u.place(idCZ, w-119, 23, 45, 28)
	u.place(idEN, w-66, 23, 45, 28)
	y := 136
	if u.packaged == nil {
		for i, id := range []int{idCatalog, idUpdates, idSettings, idLog, idHelp} {
			u.place(id, 20+i*112, 93, 104, 31)
		}
	} else {
		y = 95
	}
	u.place(idFooter, 21, h-33, w-42, 24)
	switch u.page {
	case catalogPage:
		u.layoutCatalog(y)
	case updatesPage:
		u.place(idShow, 20, y, w-193, 230)
		u.place(idCheck, w-160, y, 140, 30)
		u.place(idTable, 20, y+41, w-40, h-y-114)
		u.setWidths(idTable, w-532, 120, 122, 228)
		u.place(idWatch, 20, h-64, 148, 31)
		u.place(idUninstall, w-373, h-64, 155, 31)
		u.place(idUpdate, w-208, h-64, 188, 31)
	case settingsPage:
		u.place(idSettingsTitle, 21, y+2, w-40, 25)
		u.place(idLocaleLabel, 21, y+47, 335, 24)
		u.place(idLocale, 365, y+44, 168, 27)
		u.place(idScheduleLabel, 21, y+89, 332, 24)
		u.place(idSchedule, 365, y+85, w-385, 180)
		u.place(idSaveSettings, 21, y+127, 154, 30)
		u.place(idSettingsTip, 21, y+179, w-42, 65)
		u.place(idExport, 21, y+260, 145, 32)
		u.place(idImport, 176, y+260, 145, 32)
		u.place(idOpenApps, 331, y+260, 153, 32)
		u.place(idOpenLogs, 494, y+260, 185, 32)
		u.place(idAppInstaller, 21, y+303, 178, 32)
		u.place(idSignSettings, 211, y+303, 169, 32)
		u.place(idOpenData, 391, y+303, 223, 32)
	case signingPage:
		u.layoutSigning(y)
	case presetsPage:
		u.layoutPresets(y)
	case logPage:
		u.place(idLogBox, 20, y, w-40, h-y-112)
		u.place(idProgress, 20, h-102, w-40, 15)
		u.place(idStop, 20, h-77, 134, 30)
		u.place(idRetryFailed, 166, h-77, 186, 30)
		u.place(idOpenLogs, w-167, h-77, 147, 30)
		u.place(idRun, w-167, h-77, 147, 30)
	case editorPage:
		u.layoutEditor(y)
	case detailsPage:
		u.layoutDetails(y)
	case extrasPage:
		u.layoutExtras(y)
	case extraEditPage:
		u.layoutExtraEdit(y)
	case searchPage:
		u.place(idSearchTerm, 20, y, w-223, 27)
		u.place(idSearch, w-192, y, 172, 28)
		u.place(idSearchTable, 20, y+40, w-40, h-y-140)
		u.setWidths(idSearchTable, w-398, 342)
		u.place(idSearchHint, 21, h-94, w-42, 23)
		u.place(idBack, 20, h-68, 97, 30)
		u.place(idUse, w-223, h-68, 203, 30)
	case packPage:
		u.place(idPackLabel, 21, y+10, w-42, 22)
		u.place(idPackName, 20, y+40, w-40, 27)
		u.place(idFreeze, 20, y+90, w-40, 32)
		u.place(idPackTip, 21, y+139, w-42, 68)
		u.place(idPackPrivacy, 21, y+210, w-42, 34)
		u.place(idPackSign, 21, y+254, w-42, 42)
		u.place(idBack, 20, h-69, 97, 31)
		u.place(idSavePack, w-215, h-69, 195, 31)
	case helpPage:
		u.place(idHelpFull, 20, y, 225, 34)
		u.place(idHelpText, 20, y+46, w-40, h-y-97)
	}
}

func (u *ui) footer() {
	var line = u.t(u.status)
	if u.page == catalogPage {
		line = u.t("Zaškrtnuto %d z %d    •    Zobrazeno %d", len(u.c.Selected), len(u.c.Apps), len(u.visible))
		if u.status != "" {
			line += "    •    " + u.t(u.status)
		}
	}
	if u.page == updatesPage {
		count := 0
		for _, a := range u.c.Apps {
			if a.Track && u.report.Items[a.ID].State == stateAvailable {
				count++
			}
		}
		line = u.t("Aktualizace: %d", count)
		if date, err := time.Parse(time.RFC3339, u.report.At); err == nil {
			pattern := "2. 1. 2006 15:04"
			if u.lang() == "en" {
				pattern = "2006-01-02 15:04"
			}
			line += "    •    " + u.t("Poslední kontrola: ") + date.Local().Format(pattern)
		}
		if u.report.Error != "" {
			line += "    •    " + u.t("Kontrola WinGetu zaznamenala chybu")
		}
		if u.status != "" {
			line += "    •    " + u.t(u.status)
		}
	}
	if u.busy && line == "" {
		line = u.t("Úloha probíhá…")
	}
	u.set(idFooter, line)
}

func (u *ui) toggleJobButtons() {
	var cz, en uintptr
	if !u.busy {
		if u.lang() == "en" {
			cz = 1
		} else {
			en = 1
		}
	}
	enableWindow.Call(u.controls[idCZ], cz)
	enableWindow.Call(u.controls[idEN], en)
	for _, id := range []int{idStop, idInstall, idBundle, idUpdate, idUninstall, idCheck, idRun, idSearch, idSavePack, idSaveSettings, idAdd, idEdit, idDelete, idWatch, idSaveApp, idImport, idAll, idNone, idSignSave, idSignSettings, idWebRefresh, idWebMode, idUncheckMarked, idUndo, idPresets, idPresetLoad, idPresetSave, idPresetDelete, idRetryFailed, idKind, idBrowse, idDetails, idFiles, idBack, idPortableBrowse, idPortablePickEntry} {
		h := u.controls[id]
		if h == 0 {
			continue
		}
		var allowed uintptr
		if (id == idStop && u.busy) || (id != idStop && !u.busy) {
			allowed = 1
		}
		if (id == idUndo && len(u.catalogUndo) == 0) || (id == idRetryFailed && u.retryBatch == nil) {
			allowed = 0
		}
		enableWindow.Call(h, allowed)
	}
}

func (u *ui) refreshTable() {
	h := u.controls[idTable]
	if h == 0 {
		return
	}
	var last string
	if i := u.selectedDataIndex(idTable); i >= 0 && i < len(u.visible) {
		last = u.visible[i].ID
	}
	wasFilling := u.filling
	u.filling = true
	sendW.Call(h, 11, 0, 0)
	sendW.Call(h, lvmDeleteAll, 0, 0)
	u.visible = nil
	for _, a := range u.c.Apps {
		info := u.report.Items[a.ID]
		state := info.State
		if state == "" {
			state = "—"
		}
		if !a.Track || (u.updateFilter == "available" && state != stateAvailable) ||
			(u.updateFilter == "installed" && info.Installed == "" && state != stateInstalled) ||
			(u.updateFilter == "unknown" && state != stateUnknown) {
			continue
		}
		u.visible = append(u.visible, a)
	}
	u.applyTableSort(u.updatesSort, updateColumns, true)
	for i, a := range u.visible {
		info := u.report.Items[a.ID]
		state := info.State
		if state == "" {
			state = "—"
		}
		row := u.row(idTable, i, []string{a.Name, info.Installed, info.Available, u.t(state)}, false)
		if a.ID == last && row >= 0 {
			u.selectRow(idTable, row)
		}
	}
	sendW.Call(h, 11, 1, 0)
	invalidate.Call(h, 0, 1)
	u.filling = wasFilling
	u.footer()
}

func sourceName(s string) string {
	switch s {
	case wingetKind:
		return "WinGet"
	case urlKind:
		return "HTTPS"
	case localKind:
		return "Místní soubor"
	case portableKind:
		return "Přenosná složka"
	case feedKind:
		return "Zdroj verzí"
	default:
		return s
	}
}

func (u *ui) save(next config) bool {
	stored, _, err := storeCatalog(u.dir, next, false)
	if err != nil {
		u.alert("Změnu nelze uložit. " + err.Error())
		return false
	}
	u.c = stored
	return true
}

func (u *ui) changeSelection(ids []string) {
	u.c.Selected = ids
	u.status = ""
	u.refreshCatalog(false)
}

func (u *ui) onNotify(n *notification, raw uintptr) {
	if n.code == -108 && int(n.id) == idTable && (u.page == catalogPage || u.page == updatesPage) {
		u.sortTable(int((*listNotify)(unsafe.Pointer(raw)).sub))
		return
	}
	if u.page == catalogPage && int(n.id) == idTable {
		switch n.code {
		case -101: // LVN_ITEMCHANGED
			u.onCatalogCheck((*listNotify)(unsafe.Pointer(raw)))
		case -109: // LVN_BEGINDRAG
			u.beginCatalogDrag(int((*listNotify)(unsafe.Pointer(raw)).item))
		case -3: // NM_DBLCLK
			u.catalogDoubleClick((*listNotify)(unsafe.Pointer(raw)))
		}
		return
	}
	if n.code == -3 {
		switch int(n.id) {
		case idTable:
			if a := u.current(idTable); a != nil && !u.busy {
				u.openEditor(a)
			}
		case idSearchTable:
			u.useSearch()
		case idExtrasTable:
			u.editExtra(false)
		case idPresetTable:
			u.usePreset(false)
		}
	}
}

func (u *ui) current(id int) *app {
	i := u.selectedDataIndex(id)
	if i < 0 || i >= len(u.visible) {
		return nil
	}
	a := u.visible[i]
	return &a
}

func (u *ui) reReadReport() {
	var r report
	if err := loadJSON(filepath.Join(u.dir, "aktualizace.json"), &r); err == nil && r.Computer == computerKey() {
		u.report = r
	}
}

func (u *ui) openExternal(path string) {
	op, target := utf16("open"), utf16(path)
	r, _, _ := shell.NewProc("ShellExecuteW").Call(u.h, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	runtime.KeepAlive(op)
	runtime.KeepAlive(target)
	if r <= 32 {
		u.alert("Položku se nepodařilo otevřít.")
	}
}

func (u *ui) settingsSave() {
	locale := u.value(idLocale)
	if locale != "" && !localePattern.MatchString(locale) {
		u.alert("Zadejte kód jazyka, například cs-CZ, nebo pole ponechte prázdné.")
		return
	}
	index := u.comboIndex(idSchedule)
	if index < 0 || index > 2 {
		return
	}
	mode := []string{"", "check", "update"}[index]
	if mode == "update" && u.c.Schedule != mode &&
		!u.confirm("Povolit automatickou instalaci aktualizací u všech sledovaných aplikací? Případné licenční smlouvy obslouží WinGet.") {
		return
	}
	next := u.c
	next.Locale, next.Schedule = locale, mode
	if mode == u.c.Schedule && mode == "" {
		if u.save(next) {
			u.status = "Nastavení uloženo."
			u.footer()
		}
		return
	}
	old := u.c
	u.start(false, func(ctx context.Context, log func(string)) (string, func(), error) {
		return "Nastavení uloženo.", func() {
			if !u.save(next) {
				if err := taskChange(context.Background(), u.exe, u.dir, old.Schedule); err != nil {
					u.alert("Nepodařilo se vrátit plán do předchozího stavu. " + err.Error())
				}
			} else {
				u.status = "Nastavení uloženo."
			}
		}, taskChange(ctx, u.exe, u.dir, mode)
	})
}

func (u *ui) profileDialog(export bool) {
	path, err := u.fileDialog(export, "Profil Kamdar (*.json)|*.json", "json", "")
	if err != nil {
		u.alert(err.Error())
		return
	}
	if path == "" {
		return
	}
	if export {
		apps, sourceErr := relativeSources(u.dir, u.c.Apps)
		if sourceErr != nil {
			u.alert(sourceErr.Error())
			return
		}
		if !strings.EqualFold(filepath.Dir(path), u.dir) && slices.ContainsFunc(apps, func(a app) bool { return a.Kind == localKind || a.Kind == portableKind || len(a.Extras) > 0 }) {
			u.alert("Profil s vlastními soubory uložte vedle Kamdar Installeru. Při přenosu přiložte i složku Zdroje.")
			return
		}
		err = writeJSON(path, profile{Schema: format, Apps: apps, Selected: u.c.Selected, Locale: u.c.Locale, Revision: catalogRevision})
	} else {
		var p profile
		if err = loadJSON(path, &p); err == nil {
			enrichCatalog(p.Apps, p.Revision)
			p.Apps, err = catalogSources(filepath.Dir(path), p.Apps)
			if err == nil {
				err = validateProfile(p)
			}
		}
		if err == nil && u.confirm(u.t("Nahradit katalog a výběr položkami z profilu (%d aplikací)?", len(p.Apps))) {
			next := u.c
			next.Apps, next.Selected, next.Locale = p.Apps, p.Selected, p.Locale
			suspended := next.Schedule == "update"
			if suspended {
				next.Schedule = "check"
			}
			if u.save(next) {
				u.catalogUndo = nil
				u.report = report{}
				u.status = "Profil importován."
				if suspended {
					u.status = u.t("Profil importován.") + u.t(" Plán nyní pouze kontroluje aktualizace.")
				}
				u.render(settingsPage)
			}
			return
		}
		if err == nil {
			return
		}
	}
	if err != nil {
		u.alert(err.Error())
	} else {
		u.status = "Profil exportován."
		u.footer()
	}
}

func (u *ui) onCommand(id, code int) {
	if u.filling {
		return
	}
	switch id {
	case idCZ:
		u.setLanguage("cs")
	case idEN:
		u.setLanguage("en")
	case idFilter:
		if code == 0x300 {
			u.filter = u.value(idFilter)
			u.refreshCatalog(true)
		}
	case idSelectedOnly:
		u.selectedOnly = u.check(idSelectedOnly)
		u.refreshCatalog(true)
	case idGroup:
		if code == 1 {
			selected, _, _ := sendW.Call(u.controls[idGroup], 0x188, 0, 0) // LB_GETCURSEL
			index := int(int32(selected))
			if index >= 0 && index < len(u.categories) {
				u.category = ""
				if index != 0 {
					u.category = u.categories[index]
				}
				u.refreshCatalog(true)
			}
		}
	case idShow:
		if code == 1 {
			i := u.comboIndex(idShow)
			if i >= 0 && i < 4 {
				u.updateFilter = []string{"", "available", "installed", "unknown"}[i]
				u.refreshTable()
			}
		}
	case idCatalog:
		u.render(catalogPage)
	case idUpdates:
		u.reReadReport()
		u.render(updatesPage)
	case idSettings:
		u.render(settingsPage)
	case idLog:
		u.render(logPage)
	case idHelp:
		u.render(helpPage)
	case idHelpFull:
		u.openFullHelp()
	case idOpenData:
		u.openExternal(u.dir)
	case idAll:
		u.changeMarkedChecks(true)
	case idUncheckMarked:
		u.changeMarkedChecks(false)
	case idNone:
		u.changeSelection(nil)
	case idUndo:
		u.undoCatalog()
	case idPresets:
		u.render(presetsPage)
	case idPresetSave:
		u.savePreset()
	case idPresetLoad, idPresetDelete:
		u.usePreset(id == idPresetDelete)
	case idRetryFailed:
		u.retryFailures()
	case idAdd:
		u.droppedPaths = nil
		u.openEditor(nil)
	case idEdit, idWatch:
		if a := u.current(idTable); a != nil {
			u.openEditor(a)
		} else {
			u.alert("Označte aplikaci.")
		}
	case idDelete:
		u.deleteMarked()
	case idInstall:
		u.installSelection(install)
	case idBundle:
		if len(u.c.Selected) == 0 {
			u.alert("Zaškrtněte aplikace, které mají být v balíčku.")
		} else {
			u.render(packPage)
		}
	case idCheck:
		u.checkUpdates()
	case idUpdate:
		u.installSelection(update)
	case idUninstall:
		u.installSelection(remove)
	case idSaveSettings:
		u.settingsSave()
	case idSignSettings:
		u.render(signingPage)
	case idSignBrowse:
		u.browseSignTool()
	case idSignSave:
		u.saveSigning()
	case idExport, idImport:
		if !u.busy {
			u.profileDialog(id == idExport)
		}
	case idOpenLogs:
		path := filepath.Join(u.dir, "Protokoly")
		if err := os.MkdirAll(path, 0700); err != nil {
			u.alert(err.Error())
		} else {
			u.openExternal(path)
		}
	case idOpenApps:
		u.openExternal("ms-settings:appsfeatures")
	case idAppInstaller:
		u.openExternal("ms-windows-store://pdp/?ProductId=9NBLGGH4NNS1")
	case idStop:
		if u.cancel != nil {
			u.cancel()
			u.status = "Fronta se zastaví po dokončení právě běžící instalace."
			u.footer()
		}
	case idRun:
		u.runPackage()
	case idBack:
		if u.page == editorPage {
			u.droppedPaths = nil
		}
		switch u.page {
		case signingPage:
			u.render(settingsPage)
		case searchPage, detailsPage:
			u.render(editorPage)
		case extrasPage:
			u.form = u.extraOriginal
			u.render(editorPage)
		case extraEditPage:
			u.render(extrasPage)
		default:
			u.render(catalogPage)
		}
	case idDetails:
		u.form = u.readForm()
		u.render(detailsPage)
	case idUseDetails:
		u.readDetails()
		u.render(editorPage)
	case idFiles:
		u.form = u.readForm()
		u.extraOriginal, u.extraIndex = u.form, -1
		u.render(extrasPage)
	case idExtraRootBrowse:
		if path := u.chooseFolder(); path != "" {
			u.set(idExtraRoot, path)
		}
	case idExtraAddFile, idExtraAddFolder:
		u.addExtra(id == idExtraAddFolder)
	case idExtraEdit, idExtraDelete:
		u.editExtra(id == idExtraDelete)
	case idExtraUseList:
		u.useExtras()
	case idExtraBrowse:
		if path := u.pickExtra(u.extraDraft.Directory); path != "" {
			u.set(idExtraSource, path)
		}
	case idExtraSave:
		u.saveExtra()
	case idKind:
		if code == 1 {
			u.switchKind()
		}
	case idBrowse:
		u.browseInstaller()
	case idPortableBrowse:
		u.browsePortable()
	case idPortablePickEntry:
		u.pickPortableEntry()
	case idCalc:
		u.calculateHash()
	case idFind:
		u.form = u.readForm()
		u.searchResults = nil
		u.render(searchPage)
	case idSearch:
		u.searchCatalog()
	case idUse:
		u.useSearch()
	case idSaveApp:
		u.saveEditor()
	case idWebMode:
		u.switchWebMode()
	case idWebRefresh:
		a := u.readForm()
		if a.Kind == localKind {
			u.loadLocalApp(a)
		} else {
			u.loadWebApp(a)
		}
	case idSavePack:
		u.buildPackage()
	}
}

func (u *ui) queue(event func()) {
	u.events <- event
	postW.Call(u.h, wmAppMessage, 0, 0)
}

func (u *ui) start(showLog bool, work func(context.Context, func(string)) (string, func(), error)) {
	if u.busy {
		u.alert("Počkejte na dokončení aktuální úlohy.")
		return
	}
	ctx, cancel := context.WithCancel(languageContext(context.Background(), u.lang()))
	u.busy, u.cancel = true, cancel
	u.progress, u.total = 0, 0
	u.status = "Úloha probíhá…"
	if showLog {
		u.render(logPage)
	}
	u.toggleJobButtons()
	u.footer()
	go func() {
		var callback func()
		var status string
		release, err := lockJobs()
		if err == nil {
			log, closeLog := u.newLog()
			status, callback, err = work(ctx, log)
			if err != nil {
				log(tr(contextLanguage(ctx), "Chyba: ") + translatedError(contextLanguage(ctx), err.Error()))
			}
			closeLog()
			release()
		}
		cancel()
		u.queue(func() {
			u.cancel = nil
			u.busy = false
			u.status = status
			if err == nil && callback != nil {
				callback()
			}
			if u.page == catalogPage {
				u.refreshCatalog(false)
			}
			if err != nil {
				u.status = "Úloha skončila s chybou."
				if !errors.Is(err, context.Canceled) {
					u.alert(err.Error())
				}
			}
			u.toggleJobButtons()
			u.footer()
		})
	}()
}

func (u *ui) appendLog(line string) {
	if u.logText.Len() > 900000 {
		u.logText.Reset()
		u.set(idLogBox, "")
	}
	u.logText.WriteString(line + "\n")
	if h := u.controls[idLogBox]; h != 0 {
		addLine(h, line)
	}
}

func (u *ui) newLog() (func(string), func()) {
	logFile := createLog(u.dir)
	return func(s string) {
			line := time.Now().Format("15:04:05") + "  " + s
			if logFile != nil {
				fmt.Fprintln(logFile, line)
			}
			u.queue(func() { u.appendLog(line) })
		}, func() {
			if logFile != nil {
				logFile.Close()
			}
		}
}

func (u *ui) setProgress(current, total int) {
	u.queue(func() {
		u.progress, u.total = current, total
		u.updateProgress()
	})
}

func (u *ui) updateProgress() {
	if h := u.controls[idProgress]; h != 0 {
		sendW.Call(h, 0x406, 0, uintptr(max(1, u.total)))
		sendW.Call(h, 0x402, uintptr(u.progress), 0)
	}
}

func (u *ui) checkUpdates() {
	apps := tracked(u.c.Apps)
	if len(apps) == 0 {
		u.alert("V katalogu teď není žádná sledovaná aplikace.")
		return
	}
	u.start(true, func(ctx context.Context, log func(string)) (string, func(), error) {
		log(tr(contextLanguage(ctx), "Kontrola aktualizací sledovaných aplikací."))
		r := inspect(ctx, windowsEnv, apps, log)
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		err := writeJSON(filepath.Join(u.dir, "aktualizace.json"), r)
		for _, a := range apps {
			item := r.Items[a.ID]
			if item.State == stateAvailable || (item.State == stateUnknown && a.Kind != wingetKind) {
				log(fmt.Sprintf("%s: %s %s %s", a.Name, tr(contextLanguage(ctx), item.State), item.Available, translatedError(contextLanguage(ctx), item.Detail)))
			}
		}
		return "Kontrola dokončena.", func() { u.report = r; u.render(updatesPage) }, err
	})
}

func (u *ui) installSelection(mode operation) {
	var apps []app
	var question string
	switch mode {
	case install:
		apps = selectedApps(u.c.Apps, u.c.Selected)
	case update:
		apps = tracked(u.c.Apps)
	case remove:
		a := u.current(idTable)
		if a == nil || a.Kind != wingetKind {
			u.alert("Označte aplikaci se zdrojem WinGet. Vlastní aplikace lze odinstalovat v Nastavení Windows.")
			return
		}
		apps = []app{*a}
		question = u.t("Odinstalovat aplikaci „%s“ z Windows?", a.Name)
	}
	if len(apps) == 0 {
		u.alert("Vyberte aplikace v katalogu.")
		return
	}
	if question != "" && !u.confirm(question) {
		return
	}
	u.prepareInstallation(applicationBatch{apps: apps, mode: mode, locale: u.c.Locale})
}

func (u *ui) buildPackage() {
	label := u.value(idPackName)
	if label == "" || !safeText(label, 256) {
		u.alert("Zadejte název balíčku do 256 bajtů.")
		return
	}
	path, err := u.fileDialog(true, "Instalační balíček (*.exe)|*.exe", "exe", "Kamdar-Balicek.exe")
	if err != nil {
		u.alert(err.Error())
		return
	}
	if path == "" {
		return
	}
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		u.alert("Název instalačního balíčku musí končit příponou .exe.")
		return
	}
	freeze := u.check(idFreeze)
	p := bundle{Schema: bundleFormat, Apps: selectedApps(u.c.Apps, u.c.Selected), Locale: u.c.Locale, Label: label, Language: u.lang()}
	var signer func(context.Context, string) error
	if cfg := u.c.Signing; cfg != nil {
		settings := *cfg
		signer = func(ctx context.Context, file string) error {
			return signWindowsBundle(ctx, file, settings)
		}
	}

	u.start(true, func(ctx context.Context, log func(string)) (string, func(), error) {
		log(tr(contextLanguage(ctx), "Vytvářím instalační balíček s %d aplikacemi.", len(p.Apps)))
		err := pack(ctx, u.exe, path, p, freeze, windowsEnv.verify, log, signer, u.webInstallPolicy())
		if err != nil {
			return "", nil, err
		}
		log(tr(contextLanguage(ctx), "Uloženo: ") + path)
		return "Balíček byl vytvořen.", func() {
			dialogBox(u.h, u.t("Balíček je připraven ke spuštění.")+"\n\n"+path, u.t("Instalační balíček"), 0x40)
		}, nil
	})
}

func (u *ui) runPackage() {
	p := u.packaged
	u.prepareInstallation(applicationBatch{apps: p.manifest.Apps, locale: p.manifest.Locale, mode: install, payload: p.payload})
}
