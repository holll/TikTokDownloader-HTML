@echo off
setlocal enabledelayedexpansion

REM ======================================================
REM         Multi-Platform Build Script
REM   Versioning (Git Tag + Commit + Build Time)
REM ======================================================

echo ----------------------------------------------------
echo Building multi-platform binaries...
echo ----------------------------------------------------

REM Describe the checked-out revision, not just the most recent release.
set "VERSION=dev"
for /f "delims=" %%a in ('git rev-parse --short^=12 HEAD 2^>nul') do set "VERSION=dev+%%a"
for /f "delims=" %%a in ('git describe --tags --dirty --match "v[0-9]*" 2^>nul') do set "VERSION=%%a"

REM Get short commit hash for the text summary.
for /f "delims=" %%a in ('git rev-parse --short HEAD 2^>nul') do set "COMMIT=%%a"

REM Use the same RFC3339 UTC format as scripts/build.sh.
set "BUILDTIME="
for /f "delims=" %%a in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ', [Globalization.CultureInfo]::InvariantCulture)"') do set "BUILDTIME=%%a"
if not defined BUILDTIME (
    echo Could not determine the build time. >&2
    exit /b 1
)

echo Version: %VERSION%
echo Commit:  %COMMIT%
echo Time:    %BUILDTIME%
echo.

REM Output directory
set OUTDIR=dist
if not exist %OUTDIR% mkdir %OUTDIR%

REM Extract project name from go.mod (last segment of module path)
for /f "tokens=2" %%i in ('findstr /r "^module" go.mod') do set APPNAME=%%~nxi
if "%APPNAME%"=="" set APPNAME=TikTokDownloader-HTML
echo Project: %APPNAME%

REM Write version info
echo Version=%VERSION%> %OUTDIR%\version.txt
echo Commit=%COMMIT%>> %OUTDIR%\version.txt
echo BuildTime=%BUILDTIME%>> %OUTDIR%\version.txt

REM =======================
REM   Target platforms
REM =======================
set TARGETS=^
windows/amd64 ^
linux/amd64

REM ==========================
REM   Build loop
REM ==========================
for %%T in (%TARGETS%) do (
    for /f "tokens=1,2 delims=/" %%a in ("%%T") do (
        set GOOS=%%a
        set GOARCH=%%b
        set GOARM=
        set CGO_ENABLED=0

        REM ARM variant
        if "!GOARCH!"=="armv7" (
            set GOARCH=arm
            set GOARM=7
        )

        set EXT=
        if "!GOOS!"=="windows" set EXT=.exe

        set OUTFILE=%OUTDIR%\%APPNAME%_!GOOS!_!GOARCH!!EXT!

        echo ---------------------------------------------------
        echo Building !OUTFILE!
        echo ---------------------------------------------------

        go build ^
            -o "!OUTFILE!" ^
            -trimpath ^
            -ldflags "-s -w -X main.buildVersion=!VERSION! -X main.buildTime=!BUILDTIME!" ^
            .

        if errorlevel 1 (
            echo.
            echo Build failed: !GOOS!/!GOARCH!
            pause
            exit /b 1
        )
    )
)

echo.
echo ===========================================
echo All builds completed successfully!
echo Binaries in: %OUTDIR%
echo ===========================================
echo.

pause
