@echo off
setlocal
cd /d "%~dp0"
title NX620v Suite

set "GOARCH=amd64"
set "LABEL=x64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" (
    set "GOARCH=arm64"
    set "LABEL=arm64"
)
set "BIN=%~dp0nx-wake\dist\NX620v-Suite-Windows-%LABEL%.exe"

if not exist "%BIN%" (
    where go >nul 2>&1
    if errorlevel 1 (
        if exist "%LOCALAPPDATA%\Programs\go\bin\go.exe" (
            set "GO_BIN=%LOCALAPPDATA%\Programs\go\bin\go.exe"
        ) else (
            echo [ERRO] Binario "%BIN%" nao encontrado e Go nao esta instalado.
            echo Baixe NX620v-Suite-Windows-%LABEL%.exe nas Releases do GitHub ou instale Go 1.27+.
            pause
            exit /b 1
        )
    ) else (
        set "GO_BIN=go"
    )
    echo Compilando NX620v Suite Launcher para Windows (%LABEL%)...
    pushd "%~dp0nx-wake"
    if not exist "dist" mkdir "dist"
    set "CGO_ENABLED=0"
    set "GOOS=windows"
    "%GO_BIN%" build -trimpath -buildvcs=false -ldflags="-s -w" -o "dist\NX620v-Suite-Windows-%LABEL%.exe" .
    if errorlevel 1 (
        popd
        pause
        exit /b 1
    )
    popd
)

"%BIN%" %*
if errorlevel 1 (
    echo.
    echo [AVISO] Nao foi possivel acordar o nx-router no NX620v.
    pause
)
endlocal
