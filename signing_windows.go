package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func findSignTool() string {
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		if !filepath.IsAbs(base) {
			continue
		}
		sdk := filepath.Join(base, "Windows Kits", "10", "bin")
		versioned, _ := filepath.Glob(filepath.Join(sdk, "*", arch, "signtool.exe"))
		var latest, version string
		for _, path := range versioned {
			v := filepath.Base(filepath.Dir(filepath.Dir(path)))
			if !versionPattern.MatchString(v) {
				continue
			}
			if cmp, ok := compareVersions(version, v); latest == "" || ok && cmp < 0 {
				latest, version = path, v
			}
		}
		if latest != "" {
			return latest
		}
		if path := filepath.Join(sdk, arch, "signtool.exe"); regularFile(path) {
			return path
		}
	}
	return ""
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func signWindowsBundle(ctx context.Context, path string, config signingSettings) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	lang := contextLanguage(ctx)
	tool := config.Tool
	if tool == "" {
		tool = findSignTool()
	}
	if tool == "" || !regularFile(tool) {
		return errors.New("SignTool nebyl nalezen. Zadejte cestu k nástroji z Windows SDK.")
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	// The PE certificate table offset is an unsigned 32-bit file offset.
	if st.Size() > int64(^uint32(0))-7 {
		return errors.New("balíček je příliš velký pro vložený podpis Authenticode")
	}
	if err := signCommand(ctx, tool, "SignTool nepodepsal balíček", "sign", "/s", "My", "/sha1",
		config.Thumbprint, "/fd", "SHA256", "/tr", config.timestamp(), "/td", "SHA256", path); err != nil {
		return err
	}
	if err := signCommand(ctx, tool, "SignTool neověřil podpis s časovým razítkem",
		"verify", "/pa", "/tw", path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err = f.Stat()
	if err != nil {
		return err
	}
	layout, err := readPE(f, st.Size())
	if err != nil {
		return err
	}
	if layout.certificate == 0 {
		return errors.New(tr(lang, "soubor neobsahuje vložený podpis Authenticode"))
	}
	return nil
}

func signCommand(ctx context.Context, tool, failure string, args ...string) error {
	out, code, err := command(ctx, tool, nil, args...)
	label := tr(contextLanguage(ctx), failure)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if code != 0 {
		return fmt.Errorf("%s (%d): %s", label, code, strings.TrimSpace(logTail(out)))
	}
	return nil
}
