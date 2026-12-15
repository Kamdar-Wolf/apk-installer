package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func makeCallback(f func(uintptr, uint32, uintptr, uintptr) uintptr) uintptr {
	return syscall.NewCallback(f)
}

func tracked(apps []app) []app {
	var selected []app
	for _, a := range apps {
		if a.Track {
			selected = append(selected, a)
		}
	}
	return selected
}

func createLog(dir string) *os.File {
	dir = filepath.Join(dir, "Protokoly")
	if os.MkdirAll(dir, 0700) != nil {
		return nil
	}
	file, err := os.CreateTemp(dir, time.Now().Format("2006-01-02_15-04-05")+"-*.log")
	if err != nil {
		return nil
	}
	return file
}

func scheduled(dir string) {
	config, err := readConfig(dir)
	if err != nil || config.Schedule == "" {
		return
	}
	apps := tracked(config.Apps)
	if len(apps) == 0 {
		return
	}
	release, err := lockJobs()
	if err != nil {
		return
	}
	defer release()
	file := createLog(dir)
	log := func(s string) {
		if file != nil {
			fmt.Fprintln(file, time.Now().Format(time.RFC3339), s)
		}
	}
	if file != nil {
		defer file.Close()
	}
	ctx, cancel := context.WithTimeout(languageContext(context.Background(), config.Language), 235*time.Minute)
	defer cancel()
	log(tr(config.Language, "Naplánovaná kontrola aktualizací."))
	if config.Schedule == "update" {
		runApps(ctx, windowsEnv, apps, config.Locale, update, true, nil, log, func(int, int) {})
	}
	r := inspect(ctx, windowsEnv, apps, log)
	if ctx.Err() == nil {
		if err := writeJSON(filepath.Join(dir, "aktualizace.json"), r); err != nil {
			log(err.Error())
		}
		for _, a := range apps {
			if item := r.Items[a.ID]; item.State == stateAvailable || item.State == stateUnknown {
				log(fmt.Sprintf("%s: %s %s %s", a.Name, tr(config.Language, item.State), item.Available, translatedError(config.Language, item.Detail)))
			}
		}
	}
}

func managerInstance() (uintptr, bool) {
	name := utf16(`Local\KamdarInstaller.Manager.v1`)
	handle, _, err := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle != 0 && err == syscall.Errno(183) {
		syscall.CloseHandle(syscall.Handle(handle))
		windowClass := utf16("KamdarInstallerWindow")
		h, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(windowClass)), 0)
		if h != 0 {
			user32.NewProc("ShowWindow").Call(h, 9)
			user32.NewProc("SetForegroundWindow").Call(h)
		}
		return 0, false
	}
	return handle, true
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		dialogBox(0, err.Error(), "Kamdar Installer", 0x10)
		return
	}
	isScheduled := len(os.Args) > 1 && os.Args[1] == "--scheduled"
	dir := filepath.Dir(exe)
	if isScheduled && strings.EqualFold(filepath.Base(dir), "Plan") {
		dir = filepath.Dir(dir)
	}
	p, err := openBundle(exe)
	if err != nil {
		if !isScheduled {
			dialogBox(0, "Balíček se nepodařilo otevřít. "+err.Error(), "Kamdar Installer", 0x10)
		}
		return
	}
	if p != nil {
		defer p.file.Close()
	}
	if isScheduled && p == nil {
		scheduled(dir)
		return
	}
	u := ui{exe: exe, dir: dir, packaged: p}
	if p == nil {
		handle, first := managerInstance()
		if !first {
			return
		}
		if handle != 0 {
			defer syscall.CloseHandle(syscall.Handle(handle))
		}
		if err = requireWritableRoot(dir); err != nil {
			dialogBox(0, "Složka Kamdar Installeru musí umožňovat zápis. Přesuňte celou složku například do Dokumentů.\n\n"+dir+"\n"+err.Error(), "Kamdar Installer", 0x10)
			return
		}
		var missing []string
		u.c, missing, err = loadManagerConfig(dir)
		if err != nil {
			dialogBox(0, "Katalog se nepodařilo načíst. "+err.Error()+"\n\n"+filepath.Join(dir, "katalog.json"), "Kamdar Installer", 0x10)
			return
		}
		u.c.Selected = nil
		u.reReadReport()
		if len(missing) > 0 {
			details := strings.Join(missing[:min(len(missing), 8)], "\n")
			dialogBox(0, u.t("Katalog byl přenesen. Některé původní soubory chybějí. Vyberte je znovu v úpravách aplikace.")+"\n\n"+details, "Kamdar Installer", 0x30)
		}
		if u.c.Schedule != "" {
			if err := ensureTask(context.Background(), exe, dir, u.c.Schedule); err != nil {
				u.status = u.t("Pracovní kopii Plánovače nelze obnovit. Uložte plán znovu v Nastavení.")
			}
		}
	}
	u.run()
}

func requireWritableRoot(dir string) error {
	file, err := os.CreateTemp(dir, ".kamdar-write-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	return file.Close()
}

func loadManagerConfig(dir string) (config, []string, error) {
	if _, err := os.Stat(filepath.Join(dir, "katalog.json")); !errors.Is(err, os.ErrNotExist) {
		c, err := readConfig(dir)
		return c, nil, err
	}
	oldRoot := os.Getenv("LOCALAPPDATA")
	if filepath.IsAbs(oldRoot) {
		legacy := filepath.Join(oldRoot, "KamdarInstaller")
		if _, err := os.Stat(filepath.Join(legacy, "katalog.json")); err == nil {
			c, err := readConfig(legacy)
			if err != nil {
				return c, nil, err
			}
			return storeCatalog(dir, c, true)
		}
	}
	c, err := readConfig(dir)
	if err != nil {
		return c, nil, err
	}
	return storeCatalog(dir, c, false)
}
