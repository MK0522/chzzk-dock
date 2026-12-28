@echo off
setlocal DisableDelayedExpansion
pushd "%~dp0" || exit /b 1

set "PATH=C:\Program Files\Go\bin;%PATH%"

echo ======================================================
echo   CHZZK Dock - Fast Binary and Installer Build
echo ======================================================
echo.

if /i "%~1"=="--refresh-css" goto :refresh_css
set "OBS_DLL=obs-plugin\build\plugin\Release\chzzk-dock.dll"
if not exist "%OBS_DLL%" goto :missing_obs_dll
if exist "%OBS_DLL%\" goto :missing_obs_dll
for %%F in ("%OBS_DLL%") do if "%%~zF"=="0" goto :missing_obs_dll

if not exist "ui\shared\tailwind.css" (
    echo [ERROR] Missing static CSS. Run build.bat --refresh-css first.
    goto :fail
)
echo [*] Using existing ui\shared\tailwind.css

echo [*] Dependencies tidy...
call go mod tidy
if errorlevel 1 goto :fail

echo [*] Generating Windows PE Resource (Icon and Manifest)...
del /f /q resource_windows_amd64.syso rsrc_*.syso >nul 2>&1
call go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 -64 -o resource_windows_amd64.syso packaging/versioninfo.json
if errorlevel 1 goto :fail

echo [*] Building chzzk-dock.exe for fast testing...
call go build -tags obsplugin -trimpath -ldflags="-H windowsgui -s -w" -o chzzk-dock.exe .
if errorlevel 1 goto :fail

echo [SUCCESS] chzzk-dock.exe build completed!
echo.

set "ISCC="
if exist "%LOCALAPPDATA%\Programs\Inno Setup 6\ISCC.exe" set "ISCC=%LOCALAPPDATA%\Programs\Inno Setup 6\ISCC.exe"
if not defined ISCC if exist "%ProgramFiles(x86)%\Inno Setup 6\ISCC.exe" set "ISCC=%ProgramFiles(x86)%\Inno Setup 6\ISCC.exe"
if not defined ISCC if exist "%ProgramFiles%\Inno Setup 6\ISCC.exe" set "ISCC=%ProgramFiles%\Inno Setup 6\ISCC.exe"
if not defined ISCC (
    where ISCC.exe >nul 2>&1
    if not errorlevel 1 (
        for /f "delims=" %%I in ('where ISCC.exe') do set "ISCC=%%I"
    )
)

if not defined ISCC goto :no_iscc

echo [*] Inno Setup compiler detected: "%ISCC%"
echo [*] Generating Windows Installer chzzk-dock-setup.exe...
REM Only publish output from this invocation; keep the previous installer on failure.
if exist "chzzk-dock-setup-pending.exe" (
    echo [ERROR] Check the existing chzzk-dock-setup-pending.exe before building again.
    goto :fail
)
if exist "chzzk-dock-setup.exe\" goto :fail
"%ISCC%" /Fchzzk-dock-setup-pending packaging\installer.iss || goto :installer_fail
if not exist "chzzk-dock-setup-pending.exe" goto :installer_fail
for %%F in ("chzzk-dock-setup-pending.exe") do if "%%~zF"=="0" goto :installer_fail
move /y "chzzk-dock-setup-pending.exe" "chzzk-dock-setup.exe" >nul || goto :installer_fail
echo [SUCCESS] chzzk-dock-setup.exe generated!
goto :summary

:installer_fail
if not exist "chzzk-dock-setup-pending.exe\" del /q "chzzk-dock-setup-pending.exe" 2>nul
echo [ERROR] No new installer was published.
goto :fail

:no_iscc
echo [NOTICE] Inno Setup compiler ISCC.exe not found.
echo          Skipping installer generation. chzzk-dock.exe is ready.

:summary
echo.
echo ======================================================
echo   Build Artifacts Summary
echo ======================================================
if exist chzzk-dock.exe (
    echo   [Executable] chzzk-dock.exe : Ready for testing
)
if defined ISCC (
    echo   [Installer]  chzzk-dock-setup.exe : Built this run
)
echo ======================================================
echo.
popd
pause
exit /b 0

:refresh_css
where npx.cmd >nul 2>&1
if errorlevel 1 (
    echo [ERROR] npx is required to refresh Tailwind CSS.
    popd
    exit /b 1
)
set "CSS_TMP=ui\shared\tailwind.css.%RANDOM%.tmp"
if exist "%CSS_TMP%" (
    echo [ERROR] Temporary CSS path already exists. Try again.
    popd
    exit /b 1
)
call npx.cmd --yes tailwindcss@3.4.17 -i ui\shared\tailwind.input.css -o "%CSS_TMP%" --minify
if errorlevel 1 goto :css_fail
if not exist "%CSS_TMP%" goto :css_fail
move /y "%CSS_TMP%" "ui\shared\tailwind.css" >nul || goto :css_fail
echo [SUCCESS] ui\shared\tailwind.css refreshed.
popd
exit /b 0

:css_fail
if exist "%CSS_TMP%" del /q "%CSS_TMP%" >nul 2>&1
echo [ERROR] Tailwind CSS refresh failed.
popd
exit /b 1

:missing_obs_dll
echo [ERROR] Missing or empty OBS plugin DLL: "%OBS_DLL%"
echo         Build the native OBS plugin in Release mode first.
echo         See .github\workflows\release.yml ^(Build OBS Plugin from Source^).
goto :fail

:fail
echo.
echo [FATAL] Build process aborted due to errors.
popd
pause
exit /b 1
