@echo off
setlocal
cd /d "%~dp0"
where go >nul 2>nul || (echo Go 1.23+ fehlt. & pause & exit /b 1)
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0
gofmt -w main_windows.go video_windows.go
if errorlevel 1 goto fail
go test ./...
if errorlevel 1 goto fail
go build -trimpath -ldflags="-H=windowsgui -s -w" -o FluxStudioAI_3.0_V6.4_ModelManager.exe .
if errorlevel 1 goto fail
echo Fertig: FluxStudioAI_3.0_V6.4_ModelManager.exe
pause
exit /b 0
:fail
echo Build fehlgeschlagen.
pause
exit /b 1
