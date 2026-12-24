@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo Stream Deck OBS - egyszeri telepites
echo.
where py >nul 2>nul
if %errorlevel%==0 (
  py -m pip install --upgrade -r requirements.txt
) else (
  where python >nul 2>nul
  if %errorlevel%==0 (
    python -m pip install --upgrade -r requirements.txt
  ) else (
    echo [HIBA] A Python nem talalhato. Telepitsd a python.org oldalrol,
    echo        es pipald be az "Add python.exe to PATH" opciot.
    pause
    exit /b 1
  )
)
if %errorlevel% neq 0 (
  echo.
  echo [HIBA] A telepites nem sikerult.
  pause
  exit /b 1
)
echo.
echo Kesz. Ezutan a StreamDeck.vbs fajllal inditsd - nem nyilik konzolablak.
pause
