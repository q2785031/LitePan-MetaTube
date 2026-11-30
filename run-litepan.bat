@echo off
setlocal
cd /d "%~dp0"

if not exist LitePan.exe (
  echo [ERROR] LitePan.exe not found. Run build-windows-exe.bat first.
  exit /b 1
)

if not exist data mkdir data
if not exist strm mkdir strm

set LITEPAN_DATA_DIR=%~dp0data
set LITEPAN_STRM_DIR=%~dp0strm
set LITEPAN_LISTEN=:5211

echo Starting LitePan at http://127.0.0.1:5211
echo Default admin password: admin
LitePan.exe
endlocal
