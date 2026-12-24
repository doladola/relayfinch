@echo off
setlocal
"%~dp0runtime\python.exe" -I -B "%~dp0windows_setup.py" %*
set "exit_code=%ERRORLEVEL%"
if "%~1"=="" pause
exit /b %exit_code%
