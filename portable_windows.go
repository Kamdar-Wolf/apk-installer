package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func portableName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name))
	if r := []rune(name); len(r) > 90 {
		name = string(r[:90])
	}
	name = strings.TrimRight(name, ". ")
	if !validRelative(name) {
		return "Portable"
	}
	return name
}

func nativeShortcut(ctx context.Context, a app, target string) error {
	// Keep links created here in their own Start menu folder. The ID avoids
	// collisions between different portable applications with the same name.
	label := portableName(a.Name)
	id := a.ID
	if len(id) > 8 {
		id = id[len(id)-8:]
	}
	const script = `
$ErrorActionPreference = 'Stop'
$root = [Environment]::GetFolderPath('Programs')
if (-not $root) { throw 'User Start menu folder is unavailable.' }
$directory = Join-Path $root 'Kamdar Installer'
[IO.Directory]::CreateDirectory($directory) | Out-Null
$linkFile = Join-Path $directory $env:KAMDAR_PORTABLE_LINK
$shell = New-Object -ComObject WScript.Shell
$link = $shell.CreateShortcut($linkFile)
$link.TargetPath = $env:KAMDAR_PORTABLE_TARGET
$link.WorkingDirectory = [IO.Path]::GetDirectoryName($env:KAMDAR_PORTABLE_TARGET)
$link.Description = $env:KAMDAR_PORTABLE_TITLE
$link.Save()
`
	name := fmt.Sprintf("%s [%s].lnk", label, id)
	out, code, err := powershell(ctx, script, "KAMDAR_PORTABLE_LINK="+filepath.Base(name),
		"KAMDAR_PORTABLE_TARGET="+target, "KAMDAR_PORTABLE_TITLE="+a.Name)
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New(tr(contextLanguage(ctx), "Vytvoření zástupce selhalo.") + "\n" + logTail(out))
	}
	return nil
}
