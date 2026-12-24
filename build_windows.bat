@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo StreamDeckOBS.exe keszitese...
where go >nul 2>nul
if %errorlevel% neq 0 (
  echo [HIBA] A Go nincs telepitve. Csak fejleszteshez kell, a kesz exe-hez nem.
  pause
  exit /b 1
)
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64
go run github.com/akavel/rsrc@latest -ico assets\stream-deck.ico -o resource_windows.syso
go build -trimpath -ldflags="-H=windowsgui -s -w" -o StreamDeckOBS.exe .
if %errorlevel% neq 0 (
  echo [HIBA] A build nem sikerult.
  pause
  exit /b 1
)
echo Kesz: StreamDeckOBS.exe
pause
