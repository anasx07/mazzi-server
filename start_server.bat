@echo off
cd /d "%~dp0"
set PORT=8787
set MAZZI_DATA_DIR=%~dp0data

if exist "C:\Program Files (x86)\Go\bin\go.exe" (
    set "GO_BIN=C:\Program Files (x86)\Go\bin\go.exe"
) else if exist "C:\Program Files\Go\bin\go.exe" (
    set "GO_BIN=C:\Program Files\Go\bin\go.exe"
) else (
    set "GO_BIN=go"
)

echo Starting Mazzi Server on http://localhost:%PORT% ...
"%GO_BIN%" run .
pause
