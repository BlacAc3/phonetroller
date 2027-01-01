@echo off
rem Builds dist\tiltlane.exe. Needs only Go: https://go.dev/dl
cd /d "%~dp0"
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w" -o dist\tiltlane.exe . && echo Built dist\tiltlane.exe
