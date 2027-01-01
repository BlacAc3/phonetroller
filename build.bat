@echo off
rem Builds dist\phonetroller.exe. Needs only Go: https://go.dev/dl
cd /d "%~dp0"
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w" -o dist\phonetroller.exe . && echo Built dist\phonetroller.exe
