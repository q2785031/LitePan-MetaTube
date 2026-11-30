@echo off
setlocal
cd /d "%~dp0"

rem === 改成你自己代理软件的“本地 HTTP / 混合端口” ===
rem Clash 常见：http://127.0.0.1:7890
rem V2RayN 常见：http://127.0.0.1:10809
rem 如果只有 SOCKS5 端口，也可以写：socks5://127.0.0.1:1080
set "PROXY_URL=http://127.0.0.1:7890"
rem ==================================================

if not exist LitePan.exe (
  echo [ERROR] LitePan.exe not found. Put this .bat next to LitePan.exe.
  exit /b 1
)

if not exist data mkdir data
if not exist strm mkdir strm

rem 内嵌的 metatube-server 是 LitePan.exe 的子进程，会继承这几个变量。
rem NO_PROXY 保证访问本机 18080 / 5211 时不走代理。
set "HTTP_PROXY=%PROXY_URL%"
set "HTTPS_PROXY=%PROXY_URL%"
set "NO_PROXY=localhost,127.0.0.1"

set "LITEPAN_DATA_DIR=%~dp0data"
set "LITEPAN_STRM_DIR=%~dp0strm"
set "LITEPAN_LISTEN=:5211"

echo Proxy     : %PROXY_URL%
echo LitePan   : http://127.0.0.1:5211
echo MetaTube  : http://127.0.0.1:18080 (embedded)
echo.
echo 如果改过代理端口，请先修改本文件第 6 行的 PROXY_URL。
echo.

LitePan.exe
endlocal
