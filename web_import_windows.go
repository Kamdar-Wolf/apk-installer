package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

func readWebMetadata(ctx context.Context, path, kind string) (webMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	const script = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$path = $env:KAMDAR_WEB_SETUP
$result = @{ Product = ''; Version = ''; FileVersion = ''; Publisher = ''; Thumbprint = ''; Signature = '' }
if ($env:KAMDAR_WEB_TYPE -eq 'msi') {
    $installer = New-Object -ComObject WindowsInstaller.Installer
    $database = $installer.OpenDatabase($path, 0)
    $statement = 'SELECT {0}Property{0}, {0}Value{0} FROM {0}Property{0}' -f [char]96
    $view = $database.OpenView($statement)
    try {
        $view.Execute()
        while ($record = $view.Fetch()) {
            switch ($record.StringData(1)) {
                'ProductName' { $result.Product = $record.StringData(2) }
                'ProductVersion' { $result.Version = $record.StringData(2) }
            }
        }
    } finally { $view.Close() }
    if (-not $result.Product -and -not $result.Version) { throw 'MSI ProductName/ProductVersion were not found.' }
} else {
    $info = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($path)
    $result.Product = $info.ProductName
    $result.Version = $info.ProductVersion
    $result.FileVersion = $info.FileVersion
}
$signature = Get-AuthenticodeSignature -LiteralPath $path
$result.Signature = $signature.Status.ToString()
if ($signature.Status -eq 'Valid') {
    $result.Thumbprint = $signature.SignerCertificate.Thumbprint
    $result.Publisher = $signature.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName, $false)
}
$result | ConvertTo-Json -Compress
`
	out, code, err := powershell(ctx, script, "KAMDAR_WEB_SETUP="+path, "KAMDAR_WEB_TYPE="+kind)
	if err != nil {
		return webMetadata{}, err
	}
	if code != 0 {
		return webMetadata{}, fmt.Errorf("%s\n%s", tr(contextLanguage(ctx), "Windows nepřečetl údaje instalátoru."), logTail(out))
	}
	var result struct{ Product, Version, FileVersion, Publisher, Thumbprint, Signature string }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(out), "\ufeff")), &result); err != nil {
		return webMetadata{}, errors.New("Windows nepřečetl údaje instalátoru.")
	}
	lang := contextLanguage(ctx)
	switch result.Signature {
	case "Valid":
		if !signerPattern.MatchString(result.Thumbprint) {
			return webMetadata{}, errors.New("Windows nevrátil platný otisk vydavatele.")
		}
	case "NotSigned":
		result.Thumbprint, result.Publisher = "", ""
	default:
		return webMetadata{}, errors.New(tr(lang, "Windows nemohl ověřit podpis instalátoru (%s).", result.Signature))
	}
	version := normalizeWebVersion(result.Version)
	if version == "" {
		version = normalizeWebVersion(result.FileVersion)
	}
	return webMetadata{
		Product: webMetadataField(result.Product, 256), Version: version,
		Publisher: webMetadataField(result.Publisher, 256), Thumbprint: result.Thumbprint,
	}, nil
}

func (u *ui) switchWebMode() {
	a := u.readForm()
	if a.Kind != urlKind && a.Kind != localKind {
		return
	}
	if a.Kind == urlKind {
		if u.installerAdvanced && a.WebSource == "" {
			a.WebSource = a.Location
		} else if !u.installerAdvanced && a.Location == "" {
			a.Location = a.WebSource
		}
	}
	u.form, u.installerAdvanced = a, !u.installerAdvanced
	u.render(editorPage)
}

func (u *ui) loadWebApp(a app) {
	if strings.TrimSpace(a.Name) == "" || !safeText(a.Name, 256) {
		u.alert("Zadejte název aplikace.")
		return
	}
	if !safeText(a.WebSource, 8192) || !validHTTPS(a.WebSource) {
		u.alert("zadejte platnou adresu HTTPS")
		return
	}
	generation := u.editorGeneration
	u.start(false, func(ctx context.Context, log func(string)) (string, func(), error) {
		timeout, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		log(tr(contextLanguage(ctx), "Stahuji instalátor a načítám údaje…"))
		dir, err := os.MkdirTemp("", "Kamdar-Web-*")
		if err != nil {
			return "", nil, err
		}
		defer os.RemoveAll(dir)
		found, _, err := stageWebInstaller(timeout, a.WebSource, dir, request, readWebMetadata, a.Latest, a.Location)
		if err != nil {
			return "", nil, err
		}
		return "Údaje instalátoru načteny.", func() {
			if u.page != editorPage || u.editorGeneration != generation || u.installerAdvanced || u.form.Kind != urlKind {
				return
			}
			current := u.readForm()
			if current.WebSource != a.WebSource {
				return
			}
			current.ID = a.ID
			record := populateWebApp(current, found)
			u.form = record
			u.render(editorPage)
			if record.ID != "" {
				u.commitApp(record)
			}
		}, nil
	})
}

func (u *ui) webInstallPolicy() webPolicy {
	return webPolicy{metadata: readWebMetadata, approve: func(ctx context.Context, a app, found webInspection) bool {
		result := make(chan bool, 1)
		u.queue(func() {
			if ctx.Err() == nil {
				message := u.t("%s: Byl stažen nový soubor bez dříve ověřeného podpisu vydavatele. Potvrďte jen tehdy, pokud tomuto zdroji důvěřujete.", a.Name) + "\n\n" + found.URL + "\n\nSHA-256: " + found.Hash
				result <- dialogBox(u.h, message, "Kamdar Installer", 0x34|0x100) == 6
			}
		})
		select {
		case ok := <-result:
			return ok
		case <-ctx.Done():
			return false
		}
	}}
}
