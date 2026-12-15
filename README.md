# Kamdar Installer

Přenosný správce pro hromadnou instalaci a aktualizaci aplikací na Windows 10 a 11. Katalog má 157 výchozích položek, podporuje WinGet, vlastní instalátory EXE/MSI a soubory či složky kopírované po instalaci.

## Nahrání zdroje na GitHub

Nahrajte obsah této složky do kořene repozitáře, včetně `.github` a `winres`. Workflow v **Actions → Windows build** sestavuje x64 a ARM64. Soubory z něj jsou k dispozici jako artefakty daného běhu. Kód neobsahuje váš místní katalog ani certifikáty.

## Sestavení

Potřebujete Go 1.24 nebo novější. První sestavení stáhne knihovnu pro čtení webových stránek `golang.org/x/net/html`. Vestavěné Windows prostředky jsou ve dvou souborech `.syso`.

Ve Windows lze po instalaci Go spustit `Sestavit-Windows.cmd`. Vytvoří místní EXE v podsložce `dist`. [Instalace Go](https://go.dev/doc/install)

## Přenos mezi počítači

Data se ukládají do složky se spuštěným EXE. Katalog, nastavení a pojmenované sestavy jsou v `katalog.json`. Místní instalátory, přenosné složky a přílohy se při uložení zkopírují do `Zdroje`. Přenášejte celou složku. Na cílovém počítači spusťte správce a obnovte stav v kartě **Aktualizace**.

Při prvním spuštění bez místního katalogu se případný katalog z `%LOCALAPPDATA%\KamdarInstaller` přenese. Nedostupné původní soubory zobrazí dialog. Naplánované úlohy používají místní Plánovač úloh. Podpisový klíč zůstává v úložišti certifikátů.

## Správa katalogu

Záhlaví v Katalogu a Aktualizacích mění řazení. V katalogu zvýraznění slouží ke správě řádků a zaškrtnutí určuje instalační výběr. Použijte Shift+klik pro rozsah, Ctrl+klik pro jednotlivé řádky a Ctrl+A pro všechny zobrazené řádky. Delete odebere označené položky a Ctrl+Z vrátí úpravu. Přetažením do levého panelu změníte kategorii. Dvojklik nabídne instalaci dané položky.

## Instalátory a vlastní soubory

Vyplňte přesné ID WinGet, vyberte EXE/MSI, přetáhněte rozbalenou přenosnou složku nebo zadejte odkaz HTTPS. V režimu aktuální verze lze použít stabilní stránku se seznamem verzí stejného souboru, přesměrování HTTPS nebo stránku s odpočtem, která odkaz zveřejní v HTML. Jinak zadejte přímý odkaz vydavatele. Kód stránky se při vyhledávání odkazu nespouští.

Vlastní soubory se kopírují vůči skutečnému umístění instalované aplikace. Příklad pro IrfanView je `i_view64.ini` v kořeni. Jestliže Windows neumí vrátit jednoznačnou složku, ruční instalace vás nechá složku vybrat přímo na cílovém počítači.

Při instalaci můžete ponechat výchozí režim nebo volit umístění pro jednotlivé aplikace. Pro WinGet záleží na podpoře položky. Vlastní EXE/MSI zobrazují průvodce výrobce. Přenosné složky se zkopírují do vybraného cíle. Nové nepodepsané sestavení z webu vyžaduje potvrzení.

Podrobnosti jsou v **Nápovědě** v aplikaci. HTML podklady v češtině a angličtině a sdílený styl jsou ve zdrojové složce `help`.

Testy rozhraní se spouštějí v GitHub Actions na Windows.

```powershell
go test -buildvcs=false ./...
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go build -buildvcs=false -trimpath -ldflags "-H=windowsgui -s -w" -o Kamdar-Installer-x64.exe .
$env:GOARCH = "arm64"
go build -buildvcs=false -trimpath -ldflags "-H=windowsgui -s -w" -o Kamdar-Installer-arm64.exe .
```

Po změně ikony, manifestu nebo verze se soubory prostředků vytvoří příkazem `go-winres make --arch amd64,arm64` pomocí nástroje go-winres 0.3.3.

## Podpis vydání a balíčků

### Vlastní podpisový certifikát a Windows SDK

Potřebujete podpisový certifikát s privátním klíčem přístupným Windows v úložišti **Current User → Personal**. Hodnotu `OTISK_CERTIFIKATU` nahraďte jeho otiskem. K ověření lze použít SignTool dodávaný s Windows SDK. [Dokumentace SignTool](https://learn.microsoft.com/cs-cz/windows/win32/seccrypto/signtool)

```powershell
signtool sign /s My /sha1 OTISK_CERTIFIKATU /fd SHA256 /tr https://timestamp.digicert.com /td SHA256 Kamdar-Installer-x64.exe
signtool verify /pa /tw /v Kamdar-Installer-x64.exe
```

Stejný postup funguje pro ARM64 a hotové EXE balíčky. Správce umí podepisovat vytvářené balíčky automaticky v **Nastavení → Podpis balíčků**. Po zadání otisku vytvoří obsah, spustí SignTool a ověří podpis s časovým razítkem. Podepsaný EXE se uloží až po úspěšném ověření. Před vytvořením nového balíčku se z kopírované části odstraní případný původní podpis správce. Podepisuje se až výsledný soubor včetně instalačních dat. [Struktura podepsaného Windows EXE](https://learn.microsoft.com/en-us/windows/win32/secbp/understanding-pe-signatures)

### Azure Artifact Signing v GitHub Actions

Pro volitelný podepsaný build připravte účet Azure Artifact Signing s ověřenou identitou a profilem **Public Trust**. V Azure Entra nastavte federované přihlášení GitHubu pro prostředí `code-signing` a přidělte identitě roli **Artifact Signing Certificate Profile Signer**. [Nastavení Azure a GitHub Actions](https://learn.microsoft.com/azure/artifact-signing/how-to-signing-integrations)

V prostředí repozitáře `code-signing` nastavte:

| Typ | Názvy |
| --- | --- |
| Secrets | `AZURE_CLIENT_ID`, `AZURE_TENANT_ID`, `AZURE_SUBSCRIPTION_ID` |
| Variables | `SIGNING_ENDPOINT`, `SIGNING_ACCOUNT`, `SIGNING_CERTIFICATE_PROFILE` |

V **Actions → Windows build → Run workflow** zapněte `sign`. Podepsané soubory se po kontrole podpisů a časových razítek uloží do artefaktu `kamdar-windows-signed`. Nasazení vyžaduje způsobilost k ověření identity podle země a typu účtu. [Podmínky služby Azure](https://learn.microsoft.com/azure/artifact-signing/quickstart)

### SmartScreen

Pro veřejnou distribuci potřebujete veřejně důvěryhodnou identitu vydavatele. SmartScreen posuzuje také reputaci. I řádně podepsaná nová aplikace může zobrazit upozornění. Samopodepsaný certifikát je vhodný pro vývojové ověření. [Reputace ve SmartScreenu](https://learn.microsoft.com/cs-cz/windows/apps/package-and-deploy/smartscreen-reputation)
