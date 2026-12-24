@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo StreamDeckOBS.exe keszitese konzolablak nelkul...
py -m pip install --upgrade -r requirements-dev.txt
if %errorlevel% neq 0 goto :error
py -m PyInstaller --noconfirm --clean --onefile --noconsole --name StreamDeckOBS --icon assets\stream-deck.ico stream_deck.py
if %errorlevel% neq 0 goto :error
copy /y dist\StreamDeckOBS.exe StreamDeckOBS.exe >nul
echo.
echo Kesz: StreamDeckOBS.exe
echo A stream_config.json es secrets.json az exe mellett marad, igy szerkesztheto.
pause
exit /b 0
:error
echo.
echo [HIBA] Az exe keszitese nem sikerult.
pause
exit /b 1
