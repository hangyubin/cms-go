@echo off
setlocal

set TAG=%date:~0,4%%date:~5,2%%date:~8,2%%time:~0,2%%time:~3,2%%time:~6,2%
set TAG=%TAG: =0%

echo BuildTag: %TAG%

cd /d d:\iycms-go
set GOOS=linux
set GOARCH=amd64
set CGO_ENABLED=0

D:\go\bin\go.exe build -ldflags "-s -w -X iycms/internal/router.BuildTag=%TAG%" -o iycms-linux-amd64 .

if %ERRORLEVEL% EQU 0 (
    echo 编译成功！
    dir iycms-linux-amd64
) else (
    echo 编译失败，退出码: %ERRORLEVEL%
)

endlocal
