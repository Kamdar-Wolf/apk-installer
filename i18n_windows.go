package main

import "strings"

func (u *ui) lang() string {
	if u.packaged != nil {
		if u.packageLang != "" {
			return u.packageLang
		}
		return u.packaged.manifest.Language
	}
	return u.c.Language
}

func (u *ui) t(cs string, args ...any) string { return tr(u.lang(), cs, args...) }

func (u *ui) setLanguage(lang string) {
	if u.busy || u.lang() == lang || (u.lang() == "" && lang == "cs") {
		return
	}
	var text string
	var toggle bool
	var index int
	var signing [3]string
	switch u.page {
	case editorPage:
		u.form = u.readForm()
	case detailsPage:
		u.readDetails()
	case extrasPage:
		u.readExtraRoot()
		u.extraIndex = u.selectedDataIndex(idExtrasTable)
	case extraEditPage:
		u.readExtra()
	case searchPage:
		text = u.value(idSearchTerm)
	case packPage:
		text, toggle = u.value(idPackName), u.check(idFreeze)
		if text == u.t("Moje aplikace") {
			text = tr(lang, "Moje aplikace")
		}
	case signingPage:
		signing = [3]string{u.value(idSignThumb), u.value(idSignTool), u.value(idSignTime)}
	case settingsPage:
		text, index = u.value(idLocale), u.comboIndex(idSchedule)
	}
	if u.packaged != nil {
		u.packageLang = lang
	} else {
		next := u.c
		next.Language = lang
		if !u.save(next) {
			return
		}
	}
	u.status = ""
	u.render(u.page)
	switch u.page {
	case searchPage:
		u.set(idSearchTerm, text)
	case packPage:
		u.set(idPackName, text)
		u.setCheck(idFreeze, toggle)
	case signingPage:
		u.set(idSignThumb, signing[0])
		u.set(idSignTool, signing[1])
		u.set(idSignTime, signing[2])
	case settingsPage:
		u.set(idLocale, text)
		u.setCombo(idSchedule, index)
	}
}

func (u *ui) fileDialog(save bool, specification, extension, suggestion string) (string, error) {
	labels := strings.Split(specification, "|")
	for i := 0; i < len(labels); i += 2 {
		labels[i] = u.t(labels[i])
	}
	return chooseFile(u.h, save, strings.Join(labels, "|"), extension, suggestion)
}

func (u *ui) help() string {
	if u.lang() == "en" {
		return helpEN
	}
	return helpCS
}

const helpCS = `Začínáme

1. V katalogu vyhledejte aplikaci nebo vyberte kategorii vlevo.
2. Zaškrtněte požadované aplikace a klikněte na Nainstalovat výběr.
3. Pro použití na jiném počítači zvolte Vytvořit balíček EXE nebo přeneste celou složku správce včetně katalog.json a Zdroje.

Vlastní soubory

U IrfanView může být cílem například i_view64.ini. Soubor se zkopíruje do skutečné instalační složky. Nechte pole Kořen aplikace prázdné pro automatickou detekci.

Úplná nápověda popisuje přidání instalátorů, volbu umístění, aktualizace, podpisy a řešení chyb.`

const helpEN = `Getting started

1. Search for an application or choose a category in the sidebar.
2. Check the applications and click Install selection.
3. For another computer, create an EXE bundle or copy the manager folder including katalog.json and Zdroje.

Custom files

For IrfanView you can use i_view64.ini as the destination. The file is copied into the actual application folder. Leave Application root blank to use automatic detection.

The complete guide covers adding installers, choosing folders, updates, signatures and troubleshooting.`
