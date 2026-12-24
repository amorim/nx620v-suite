@echo off
setlocal
cd /d "%~dp0"
title NX620v Suite — Web NOC

set "PORT=8620"
if exist ".env" (
    for /f "usebackq tokens=1,2 delims==" %%A in (".env") do (
        if /i "%%A"=="NX620V_PORT" if not "%%B"=="" set "PORT=%%B"
    )
)

set "PY_BIN=%~dp0.venv\Scripts\python.exe"
if not exist "%PY_BIN%" (
    where python >nul 2>&1
    if errorlevel 1 (
        echo [ERRO] Python nao encontrado. Crie a virtualenv com:
        echo   uv venv .venv --python 3.12
        echo   uv pip install --python .\.venv\Scripts\python.exe -r web\requirements.txt
        pause
        exit /b 1
    )
    set "PY_BIN=python"
)

echo ========================================================
echo  NX620v Suite — Web NOC (http://127.0.0.1:%PORT%)
echo  Feche esta janela ou pressione Ctrl+C para encerrar.
echo ========================================================
echo.

start "" cmd /c "timeout /t 2 /nobreak >nul && start http://127.0.0.1:%PORT%"
"%PY_BIN%" web\run.py
if errorlevel 1 (
    echo.
    echo [AVISO] O servidor encerrou com erro.
    pause
)
endlocal
