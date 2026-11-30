@echo off
setlocal
cd /d "%~dp0"

where go >nul 2>nul
if errorlevel 1 (
  echo [ERROR] Go 1.26.6+ not found in PATH. Install Go first.
  exit /b 1
)
where npm >nul 2>nul
if errorlevel 1 (
  echo [ERROR] npm not found in PATH. Install Node.js 20+ first.
  exit /b 1
)

set GOTOOLCHAIN=local
set CGO_ENABLED=0
set GOPROXY=https://goproxy.cn,direct
set GOWORK=off

echo [1/3] Install web dependencies...
pushd web
call npm ci
if errorlevel 1 (
  echo [ERROR] npm ci failed.
  popd
  exit /b 1
)

echo [2/3] Build embedded admin UI...
call npm run build
if errorlevel 1 (
  echo [ERROR] web build failed.
  popd
  exit /b 1
)
popd

echo [3/3] Build single-file LitePan.exe...
go build -trimpath -ldflags="-s -w" -o LitePan.exe ./cmd/litepan
if errorlevel 1 (
  echo [ERROR] go build failed.
  exit /b 1
)

echo.
echo [OK] LitePan.exe created: %~dp0LitePan.exe
echo Run run-litepan.bat, then open http://127.0.0.1:5211
endlocal
