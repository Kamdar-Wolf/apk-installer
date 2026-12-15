package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

//go:embed help/Napoveda.html
var helpPageCS string

//go:embed help/Help.html
var helpPageEN string

//go:embed help/style.css
var helpStyle string

func (u *ui) openFullHelp() {
	dir := filepath.Join(u.dir, "Napoveda")
	if info, err := os.Lstat(dir); err == nil && (isLink(info) || !info.IsDir()) {
		u.alert("Složka nápovědy není dostupná.")
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		u.alert(err.Error())
		return
	}
	for name, content := range map[string]string{"Napoveda.html": helpPageCS, "Help.html": helpPageEN} {
		path := filepath.Join(dir, name)
		page := strings.Replace(content, "/* HELP_STYLE */", helpStyle, 1)
		if err := atomicWrite(path, func(file *os.File) error {
			_, err := file.WriteString(page)
			return err
		}); err != nil {
			u.alert(err.Error())
			return
		}
	}
	name := "Napoveda.html"
	if u.lang() == "en" {
		name = "Help.html"
	}
	u.openExternal(filepath.Join(dir, name))
}
