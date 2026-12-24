@echo off
setlocal
cd /d "%~dp0"
title NX620v Suite - Web NOC

set "PORT=8620"
if exist ".env" (
    for /f "usebackq tokens=1,* delims==" %%A in (".env") do (
        if /i "%%A"=="NX620V_PORT" if not "%%B"=="" (
            set "RAW_PORT=%%~B"
        )
    )
)
if defined RAW_PORT (
    set "RAW_PORT=%RAW_PORT: =%"
    set "RAW_PORT=%RAW_PORT:"=%"
    if not "%RAW_PORT%"=="" set "PORT=%RAW_PORT%"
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
    python -c "import fastapi, uvicorn, dotenv, paramiko, httpx" >nul 2>&1
    if errorlevel 1 (
        echo [ERRO] Dependencias Python ausentes. Instale com:
        echo   uv venv .venv --python 3.12
        echo   uv pip install --python .\.venv\Scripts\python.exe -r web\requirements.txt
        pause
        exit /b 1
    )
)

echo ========================================================
echo  NX620v Suite - Web NOC (http://127.0.0.1:%PORT%)
echo  Feche esta janela ou pressione Ctrl+C para encerrar.
echo ========================================================
echo.

start "" /min powershell -NoProfile -Command "for($i=0;$i -lt 30;$i++){try{$c=New-Object System.Net.Sockets.TcpClient('127.0.0.1',%PORT%);$c.Close();Start-Process 'http://127.0.0.1:%PORT%';break}catch{Start-Sleep -Milliseconds 500}}"
"%PY_BIN%" web\run.py
if errorlevel 1 (
    echo.
    echo [AVISO] O servidor encerrou com erro.
    pause
)
endlocal
