package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var shell = syscall.NewLazyDLL("shell32.dll")

var windowsEnv = environment{web: webPolicy{metadata: readWebMetadata}, winget: winget, local: inventoryRegistry, verify: checkSignature, setup: nativeSetup, root: applicationRoot, shortcut: nativeShortcut}

func systemExe(path ...string) string {
	systemRoot := os.Getenv("SystemRoot")
	if !filepath.IsAbs(systemRoot) {
		systemRoot = `C:\Windows`
	}
	return filepath.Join(append([]string{systemRoot, "System32"}, path...)...)
}

type boundedOutput struct{ bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	remaining := 4<<20 - b.Len()
	if remaining > 0 {
		b.Buffer.Write(p[:min(remaining, len(p))])
	}
	return len(p), nil
}

func command(ctx context.Context, exe string, vars []string, args ...string) (string, uint32, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if vars != nil {
		cmd.Env = append(os.Environ(), vars...)
	}
	var out boundedOutput
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.String(), 0, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.String(), uint32(exit.ExitCode()), nil
	}
	return out.String(), 0, err
}

func winget(ctx context.Context, args ...string) (string, uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Minute)
	defer cancel()
	root := os.Getenv("LOCALAPPDATA")
	if filepath.IsAbs(root) {
		alias := filepath.Join(root, "Microsoft", "WindowsApps", "winget.exe")
		out, code, err := command(ctx, alias, nil, args...)
		if err == nil || ctx.Err() != nil {
			return out, code, err
		}
		if !errors.Is(err, os.ErrNotExist) &&
			!errors.Is(err, syscall.Errno(1920)) && !errors.Is(err, syscall.Errno(5)) {
			return out, code, fmt.Errorf("WinGet: %w", err)
		}
	}
	return "", 0, errors.New("WinGet není dostupný. Nainstalujte nebo aktualizujte App Installer z Microsoft Storu a povolte alias winget.exe")
}

func powershell(ctx context.Context, script string, vars ...string) (string, uint32, error) {
	return command(ctx, systemExe("WindowsPowerShell", "v1.0", "powershell.exe"), vars,
		"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
}

type installedRecord struct{ Name, Version, Location, Icon, Uninstall string }

func readInstalledRegistry(ctx context.Context) ([]installedRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	script := `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);
$base='SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall';
$views=@([Microsoft.Win32.RegistryView]::Registry64,[Microsoft.Win32.RegistryView]::Registry32);
$hives=@([Microsoft.Win32.RegistryHive]::CurrentUser,[Microsoft.Win32.RegistryHive]::LocalMachine);
$rows=@(foreach($hive in $hives) { foreach($view in $views) {
 $root=[Microsoft.Win32.RegistryKey]::OpenBaseKey($hive,$view);
 try { $key=$root.OpenSubKey($base);
  if($null -eq $key){continue}
  try { foreach($entry in $key.GetSubKeyNames()) {
    $sub=$key.OpenSubKey($entry); if($null -eq $sub){continue}
    try { $name=[string]$sub.GetValue('DisplayName'); if($name){[pscustomobject]@{name=$name;version=[string]$sub.GetValue('DisplayVersion');location=[string]$sub.GetValue('InstallLocation');icon=[string]$sub.GetValue('DisplayIcon');uninstall=[string]$sub.GetValue('UninstallString')}} }
    finally {$sub.Dispose()}
  }} finally {$key.Dispose()}
 } finally {$root.Dispose()}
}});
ConvertTo-Json -InputObject $rows -Compress`
	out, code, err := powershell(ctx, script)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("zjištění nainstalovaných programů selhalo: %s", logTail(out))
	}
	var rows []installedRecord
	if err := readJSON(strings.NewReader(strings.TrimPrefix(out, "\ufeff")), &rows, metadataLimit); err != nil {
		return nil, fmt.Errorf("nelze přečíst seznam nainstalovaných programů: %w", err)
	}
	return rows, nil
}

func inventoryRegistry(ctx context.Context) (map[string]string, error) {
	rows, err := readInstalledRegistry(ctx)
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for _, row := range rows {
		name := strings.ToLower(strings.TrimSpace(row.Name))
		old, exists := found[name]
		cmp, compatible := compareVersions(old, row.Version)
		if !exists || old == "" || (compatible && cmp < 0) {
			found[name] = row.Version
		}
	}
	return found, nil
}

var registrySuffix = regexp.MustCompile(`(?i)^(?:\s+(?:v?[0-9][0-9.]*|\(?(?:x86|x64|arm64|32[- ]bit|64[- ]bit)\)?|version))+$`)
var registryExe = regexp.MustCompile(`(?i)^([^"]+?\.exe)(?:$|[" ,\t])`)

func installedFolder(path string) string {
	path = strings.Trim(strings.TrimSpace(path), "\"")
	for _, name := range rootVariables {
		prefix := "%" + name + "%"
		if len(path) >= len(prefix) && strings.EqualFold(path[:len(prefix)], prefix) {
			path = os.Getenv(name) + path[len(prefix):]
			break
		}
	}
	if !filepath.IsAbs(path) || !validRoot(path) {
		return ""
	}
	if stat, err := os.Stat(path); err != nil || !stat.IsDir() {
		return ""
	}
	return filepath.Clean(path)
}

func registryProgram(command string) string {
	match := registryExe.FindStringSubmatch(strings.TrimPrefix(strings.TrimSpace(command), "\""))
	if len(match) == 0 {
		return ""
	}
	path := match[1]
	if parent := installedFolder(filepath.Dir(path)); parent != "" {
		path = filepath.Join(parent, filepath.Base(path))
		if stat, err := os.Stat(path); err == nil && stat.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func registeredRoot(row installedRecord) string {
	if root := installedFolder(row.Location); root != "" {
		return root
	}
	// Uninstallers and icons originating from shared system/cache locations
	// are not evidence of an application's directory.
	for _, path := range []string{registryProgram(row.Uninstall), registryProgram(row.Icon)} {
		if path == "" {
			continue
		}
		root := filepath.Dir(path)
		base := strings.ToLower(filepath.Base(path))
		system := os.Getenv("SystemRoot")
		if base == "msiexec.exe" || base == "rundll32.exe" || base == "cmd.exe" ||
			(filepath.IsAbs(system) && atOrBelow(system, root)) ||
			strings.Contains(strings.ToLower(slashPath(root)), "/package cache") ||
			strings.Contains(strings.ToLower(slashPath(root)), "/common files") {
			continue
		}
		if strings.Contains(strings.ToLower(slashPath(root)), "/uninstall") {
			continue
		}
		if strings.EqualFold(filepath.Base(root), "bin") {
			return filepath.Dir(root)
		}
		return root
	}
	return ""
}

func applicationRoot(ctx context.Context, a app) (string, error) {
	if a.Root != "" && (a.Kind == portableKind || !a.ManualSetup) {
		path, err := expandRoot(a.Root, os.Getenv)
		if a.Kind == portableKind || err != nil {
			return path, err
		}
		if root := installedFolder(path); root != "" {
			return root, nil
		}
	}
	name := strings.TrimSpace(a.RegistryName)
	if name == "" {
		name = strings.TrimSpace(a.Detect)
	}
	if name == "" {
		name = a.Name
	}
	rows, err := readInstalledRegistry(ctx)
	if err != nil {
		return "", err
	}
	var roots []string
	add := func(root string) {
		for _, known := range roots {
			if strings.EqualFold(known, root) {
				return
			}
		}
		if root != "" {
			roots = append(roots, root)
		}
	}
	for _, row := range rows {
		registered := strings.TrimSpace(row.Name)
		if strings.EqualFold(registered, name) ||
			(a.RegistryName == "" && len(registered) > len(name) && strings.EqualFold(registered[:len(name)], name) && registrySuffix.MatchString(registered[len(name):])) {
			add(registeredRoot(row))
		}
	}
	for _, root := range roots {
		if a.InstallPath != "" && strings.EqualFold(filepath.Clean(a.InstallPath), root) {
			return root, nil
		}
	}
	if len(roots) == 1 {
		return roots[0], nil
	}
	if len(roots) > 1 {
		return "", errors.New("Windows uvádí více složek aplikace.")
	}
	if strings.EqualFold(a.Package, "IrfanSkiljan.IrfanView") {
		for _, variable := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			base := os.Getenv(variable)
			if !filepath.IsAbs(base) {
				continue
			}
			if variable == "LOCALAPPDATA" {
				base = filepath.Join(base, "Programs")
			}
			root := filepath.Join(base, "IrfanView")
			for _, name := range []string{"i_view64.exe", "i_view32.exe"} {
				if path := registryProgram(filepath.Join(root, name)); path != "" {
					add(filepath.Dir(path))
				}
			}
		}
		if len(roots) == 1 {
			return roots[0], nil
		}
	}
	return "", errors.New("Windows neuvádí jednoznačnou instalační složku aplikace.")
}

func checkSignature(ctx context.Context, path, thumb string) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	script := `$ErrorActionPreference='Stop';
$s=Get-AuthenticodeSignature -LiteralPath $env:KAMDAR_VERIFY_FILE;
if($s.Status -ne 'Valid'){ Write-Output $s.Status; exit 2 }
if($s.SignerCertificate.Thumbprint -ne $env:KAMDAR_VERIFY_CERT){ Write-Output $s.SignerCertificate.Thumbprint; exit 3 }
exit 0`
	out, code, err := powershell(ctx, script, "KAMDAR_VERIFY_FILE="+path, "KAMDAR_VERIFY_CERT="+thumb)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("podpis nebo otisk certifikátu instalátoru nesouhlasí (%s)", strings.TrimSpace(out))
	}
	return nil
}

func nativeSetup(ctx context.Context, a app, path string, background bool) (string, uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Minute)
	defer cancel()
	if a.Type == "msi" {
		uiMode := "/qn"
		if a.ManualSetup && !background {
			uiMode = "/qf"
		}
		args := append([]string{"/i", path, uiMode, "/norestart", "REBOOT=ReallySuppress"}, a.Args...)
		return command(ctx, systemExe("msiexec.exe"), nil, args...)
	}
	if a.ManualSetup && !background {
		return runInteractiveEXE(ctx, path, nil)
	}
	if a.Interactive {
		if background {
			return "", 0, errors.New("Instalační průvodce vyžaduje ruční spuštění aktualizace.")
		}
		return runInteractiveEXE(ctx, path, a.Args)
	}
	out, code, err := command(ctx, path, nil, a.Args...)
	if errors.Is(err, syscall.Errno(740)) && !background {
		code, err = runShellInstaller(ctx, path, a.Args, "runas")
	}
	return out, code, err
}

func runInteractiveEXE(ctx context.Context, path string, args []string) (string, uint32, error) {
	code, err := runShellInstaller(ctx, path, args, "open")
	return "", code, err
}

type shellExecuteInfo struct {
	size    uint32
	mask    uint32
	window  uintptr
	verb    *uint16
	file    *uint16
	params  *uint16
	dir     *uint16
	show    int32
	inst    uintptr
	idList  uintptr
	class   *uint16
	classHK uintptr
	hotkey  uint32
	icon    uintptr
	process uintptr
}

func runShellInstaller(ctx context.Context, path string, args []string, verb string) (uint32, error) {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = syscall.EscapeArg(arg)
	}
	info := shellExecuteInfo{mask: 0x40 | 0x100 | 0x400, verb: utf16(verb), file: utf16(path),
		params: utf16(strings.Join(quoted, " ")), dir: utf16(filepath.Dir(path)), show: 1}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, err := shell.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(info)
	if ok == 0 || info.process == 0 {
		return 0, fmt.Errorf("%s: %w", tr(contextLanguage(ctx), "Windows nespustil instalační soubor"), err)
	}
	defer syscall.CloseHandle(syscall.Handle(info.process))
	for {
		wait, err := syscall.WaitForSingleObject(syscall.Handle(info.process), 250)
		if err != nil {
			return 0, err
		}
		if wait == 0 {
			var code uint32
			err := syscall.GetExitCodeProcess(syscall.Handle(info.process), &code)
			return code, err
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
	}
}

func lockJobs() (func(), error) {
	runtime.LockOSThread()
	create := kernel.NewProc("CreateMutexW")
	h, _, err := create.Call(0, 0, uintptr(unsafe.Pointer(utf16(`Local\KamdarInstaller.Work.v1`))))
	if h == 0 {
		runtime.UnlockOSThread()
		return nil, err
	}
	wait, err := syscall.WaitForSingleObject(syscall.Handle(h), 0)
	if wait == 0 || wait == 0x80 {
		return func() {
			kernel.NewProc("ReleaseMutex").Call(h)
			syscall.CloseHandle(syscall.Handle(h))
			runtime.UnlockOSThread()
		}, nil
	}
	syscall.CloseHandle(syscall.Handle(h))
	runtime.UnlockOSThread()
	if err != nil {
		return nil, err
	}
	return nil, errors.New("na tomto počítači už probíhá kontrola nebo instalace Kamdar Installeru")
}

func refreshTaskExecutable(exe, dir string) (string, error) {
	taskDir := filepath.Join(dir, "Plan")
	if err := os.MkdirAll(taskDir, 0700); err != nil {
		return "", err
	}
	stableExe := filepath.Join(taskDir, "Kamdar-Installer.exe")
	if strings.EqualFold(filepath.Clean(exe), filepath.Clean(stableExe)) {
		return stableExe, nil
	}
	current, err := hashFile(exe)
	if err != nil {
		return "", err
	}
	if old, err := hashFile(stableExe); err == nil && old == current {
		return stableExe, nil
	}
	if err := atomicWrite(stableExe, func(f *os.File) error {
		src, err := os.Open(exe)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(f, src)
		return err
	}); err != nil {
		return "", fmt.Errorf("nelze uložit pracovní kopii pro plánování: %w", err)
	}
	return stableExe, nil
}

func ensureTask(ctx context.Context, exe, dir, mode string) error {
	return configureTask(ctx, exe, dir, mode, true)
}

func taskChange(ctx context.Context, exe, dir, mode string) error {
	return configureTask(ctx, exe, dir, mode, false)
}

func configureTask(ctx context.Context, exe, dir, mode string, onlyIfMoved bool) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, code, err := command(ctx, systemExe("whoami.exe"), nil, "/user", "/fo", "csv", "/nh")
	if err != nil || code != 0 {
		return fmt.Errorf("nelze zjistit SID přihlášeného uživatele (%s %v)", logTail(out), err)
	}
	row, err := csv.NewReader(strings.NewReader(out)).Read()
	if err != nil || len(row) != 2 || !strings.HasPrefix(row[1], "S-1-") || !safeText(row[1], 120) {
		return errors.New("nelze identifikovat uživatele v Plánovači úloh")
	}
	sid := row[1]
	taskName := "KamdarInstaller-" + sid
	scheduler := systemExe("schtasks.exe")
	if mode == "" {
		_, queryCode, queryErr := command(ctx, scheduler, nil, "/Query", "/TN", taskName)
		if queryErr == nil && queryCode != 0 {
			// A scheduled run also checks the saved mode before taking action.
			return nil
		}
		out, code, err := command(ctx, scheduler, nil, "/Delete", "/F", "/TN", taskName)
		if err != nil || code != 0 {
			return fmt.Errorf("nelze odebrat plánovanou úlohu (%s %v)", logTail(out), err)
		}
		return nil
	}
	stableExe, err := refreshTaskExecutable(exe, dir)
	if err != nil {
		return err
	}
	if onlyIfMoved {
		xmlText, code, err := command(ctx, scheduler, nil, "/Query", "/TN", taskName, "/XML")
		var task struct {
			Command string `xml:"Actions>Exec>Command"`
		}
		// The console variant may include a UTF-16 declaration even when the pipe is UTF-8.
		if start := strings.Index(xmlText, "<Task "); start >= 0 {
			xmlText = xmlText[start:]
		}
		if err == nil && code == 0 && xml.Unmarshal([]byte(xmlText), &task) == nil &&
			strings.EqualFold(strings.Trim(task.Command, "\""), stableExe) {
			return nil
		}
	}
	taskDir := filepath.Dir(stableExe)
	escape := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	start := time.Now().Add(5 * time.Minute).Format("2006-01-02T15:04:05")
	doc := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Triggers>
  <LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId><Delay>PT2M</Delay></LogonTrigger>
  <CalendarTrigger><StartBoundary>%s</StartBoundary><Enabled>true</Enabled><ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger>
</Triggers>
<Principals><Principal id="User"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
<Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><StartWhenAvailable>true</StartWhenAvailable><ExecutionTimeLimit>PT4H</ExecutionTimeLimit></Settings>
<Actions Context="User"><Exec><Command>%s</Command><Arguments>--scheduled</Arguments></Exec></Actions>
</Task>`, escape(sid), start, escape(sid), escape(stableExe))
	taskFile, err := os.CreateTemp(taskDir, "task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(taskFile.Name())
	_, err = taskFile.WriteString(doc)
	closeErr := taskFile.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	out, code, err = command(ctx, scheduler, nil, "/Create", "/F", "/TN", taskName, "/XML", taskFile.Name())
	if err != nil || code != 0 {
		return fmt.Errorf("Plánovač úloh odmítl registraci (%s %v)", logTail(out), err)
	}
	return nil
}

func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}
