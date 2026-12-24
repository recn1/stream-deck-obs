@echo off
rem Alternativ indito. Ajanlott inkabb a StreamDeck.vbs, mert az egyaltalan nem nyit ablakot.
cd /d "%~dp0"
if exist "%~dp0StreamDeckOBS.exe" (
  start "" "%~dp0StreamDeckOBS.exe"
) else (
  start "" /b pythonw.exe "%~dp0stream_deck.py"
)
exit /b 0
