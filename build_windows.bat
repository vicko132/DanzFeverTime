@echo off
setlocal
where go >nul 2>nul
if errorlevel 1 (
  echo Go 1.23 이상을 설치해 주세요.
  pause
  exit /b 1
)
go test ./...
if errorlevel 1 exit /b 1
go build -trimpath -ldflags "-H=windowsgui -s -w" -o "단즈의 피버타임 v0.2 실시간 베타.exe" .
if errorlevel 1 exit /b 1
echo.
echo 빌드 완료
pause
