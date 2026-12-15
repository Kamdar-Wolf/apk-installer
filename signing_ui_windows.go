package main

import "strings"

func (u *ui) renderSigning() {
	var cfg signingSettings
	if u.c.Signing != nil {
		cfg = *u.c.Signing
	}
	u.label(idSignThumbLabel, "Otisk podpisového certifikátu (Current User → Personal)")
	u.edit(idSignThumb, cfg.Thumbprint)
	u.label(idSignToolLabel, "Cesta k SignTool z Windows SDK (volitelné)")
	u.edit(idSignTool, cfg.Tool)
	u.button(idSignBrowse, "Vybrat soubor…")
	u.label(idSignTimeLabel, "Server časových razítek (HTTPS)")
	u.edit(idSignTime, cfg.timestamp())
	u.label(idSignHint, "S prázdným otiskem se balíčky vytvářejí bez podpisu. Po zadání otisku se výsledný EXE podepíše a ověří ještě před uložením.")
	u.button(idSignSave, "Uložit nastavení")
	u.button(idBack, "Zpět")
}

func (u *ui) layoutSigning(y int) {
	w, h := u.width, u.height
	u.place(idSignThumbLabel, 21, y+1, w-42, 23)
	u.place(idSignThumb, 20, y+26, w-40, 28)
	u.place(idSignToolLabel, 21, y+66, w-42, 23)
	u.place(idSignTool, 20, y+92, w-205, 28)
	u.place(idSignBrowse, w-174, y+91, 154, 30)
	u.place(idSignTimeLabel, 21, y+132, w-42, 23)
	u.place(idSignTime, 20, y+158, w-40, 28)
	u.place(idSignHint, 21, y+201, w-42, 64)
	u.place(idBack, 20, h-66, 104, 31)
	u.place(idSignSave, w-189, h-66, 169, 31)
}

func (u *ui) browseSignTool() {
	path, err := u.fileDialog(false, "Nástroj SignTool (signtool.exe)|signtool.exe", "exe", "")
	if err != nil {
		u.alert(err.Error())
	} else if path != "" {
		u.set(idSignTool, path)
	}
}

func (u *ui) saveSigning() {
	next := u.c
	next.Signing = nil
	thumb := strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '\u200e' || r == '\u200f' {
			return -1
		}
		return r
	}, u.value(idSignThumb))
	if thumb != "" {
		cfg := signingSettings{
			Thumbprint: strings.ToUpper(thumb),
			Tool:       u.value(idSignTool),
			Timestamp:  u.value(idSignTime),
		}
		if err := cfg.validate(); err != nil {
			u.alert(err.Error())
			return
		}
		next.Signing = &cfg
	}
	if u.save(next) {
		u.status = "Nastavení uloženo."
		u.render(settingsPage)
	}
}
