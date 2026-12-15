@echo off
setlocal
pushd "%~dp0" || exit /b 1
where go >nul 2>nul
if errorlevel 1 (
  echo Install Go 1.24 or newer from https://go.dev/dl/ and run this file again.
  popd
  pause
  exit /b 1
)
if not exist dist mkdir dist
set "GOOS=windows"
set "GOARCH=amd64"
set "CGO_ENABLED=0"
set "KAMDAR_ARCH=x64"
if /I "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "GOARCH=arm64"
if /I "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "GOARCH=arm64"
if /I "%GOARCH%"=="arm64" set "KAMDAR_ARCH=arm64"
go build -buildvcs=false -trimpath -ldflags "-H=windowsgui -s -w" -o "dist\Kamdar-Installer-%KAMDAR_ARCH%.exe" .
set "KAMDAR_STATUS=%ERRORLEVEL%"
if "%KAMDAR_STATUS%"=="0" echo Built: "%CD%\dist\Kamdar-Installer-%KAMDAR_ARCH%.exe"
popd
pause
exit /b %KAMDAR_STATUS%
