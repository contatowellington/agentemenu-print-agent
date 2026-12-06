@echo off
REM ============================================================
REM  Build do AgenteMenu - Assistente de Impressao (Go, Windows x64)
REM  Gera um unico AgenteMenu.PrintAgent.exe: ao abrir, ele se instala
REM  na pasta do usuario (sem administrador) e se atualiza sozinho.
REM ============================================================
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0

echo [1/3] Dependencias...
go mod tidy || exit /b 1

echo [2/3] Manifesto + icone (rsrc.syso)...
where rsrc >nul 2>nul
if %ERRORLEVEL% EQU 0 ( rsrc -manifest app.manifest -ico agentemenu.ico -o rsrc.syso ) else ( echo rsrc nao encontrado - usando rsrc.syso versionado. )

echo [3/3] Compilando...
go test ./... || exit /b 1
go build -ldflags="-s -w -H windowsgui" -o AgenteMenu.PrintAgent.exe . || exit /b 1
certutil -hashfile AgenteMenu.PrintAgent.exe SHA256
echo Build OK: AgenteMenu.PrintAgent.exe
