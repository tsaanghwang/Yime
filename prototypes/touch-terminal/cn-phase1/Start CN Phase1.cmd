@echo off
setlocal
for %%I in ("%~dp0..\..\..") do set "YIME_PHASE1_ROOT=%%~fI"
echo CN preview only. Open http://127.0.0.1:8767/ once the server is ready.
echo Press Ctrl+C here to stop. The installed keyboard is not changed.
go -C "%YIME_PHASE1_ROOT%\go-backend" run ./cmd/yime-keyboard-lab --root "%YIME_PHASE1_ROOT%" --cn-phase1 --port 8767
exit /b %ERRORLEVEL%
