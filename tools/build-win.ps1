# Build the Windows CLI + Web GUI exe into dist/fishsend.exe
$ErrorActionPreference = "Stop"
$ws = Split-Path -Parent $PSScriptRoot   # fishsend/

# 工具链已搬到系统位置（2026-12-26）：
#   Go -> C:\Tools\Go（GOROOT / PATH）
#   Go 模块缓存 -> %USERPROFILE%\go，构建缓存 -> %LOCALAPPDATA%\go-build（Go 默认位置）
# 这里只在环境变量缺失时回退，不再把缓存写回工作区的 tools 目录。
$goRoot = if ($env:GOROOT) { $env:GOROOT } elseif (Test-Path "C:\Tools\Go\bin\go.exe") { "C:\Tools\Go" } else { "C:\Program Files\Go" }
$goExe = Join-Path $goRoot "bin\go.exe"
if (-not (Test-Path $goExe)) { throw "go.exe not found (GOROOT=$goRoot)" }

$env:GOPROXY = "https://goproxy.cn,direct"
$env:GOSUMDB = "off"
$env:GOTOOLCHAIN = "local"
$env:CGO_ENABLED = "0"
New-Item -ItemType Directory -Force -Path "$ws\dist" | Out-Null
Set-Location $ws
# 单一版本源：根目录 VERSION 文件；每次发版只改那一处，两端一起递增。
$version = (Get-Content "$ws\VERSION" -Raw).Trim()
# -H=windowsgui：GUI 子系统，双击不弹黑框。
# -X main.version：把 VERSION 注入 PC 端（const 已改成 var）。
# 代码里 attachParentConsole() 会在「带参数从命令行启动」时把父控制台接回来，
# 所以 CLI（send/recv/bench...）照样有输出，不受影响。
& $goExe build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=$version" -o "$ws\dist\fishsend.exe" ./cmd/fishsend
if ($LASTEXITCODE -ne 0) { throw "go build failed: $LASTEXITCODE" }
# Go 的 windowsgui 构建不生成图标资源；把 .ico 嵌进 PE，Explorer/快捷方式/任务栏
# 才会显示 YYsend 图标（仅在运行时设置 HICON 只能改窗口图标）。
& "$PSScriptRoot\embed-icon.ps1" -Exe "$ws\dist\fishsend.exe" -Ico "$ws\design\icons\yysend.ico"
Copy-Item "$ws\dist\fishsend.exe" "$ws\dist\YYsend.exe" -Force
Get-Item "$ws\dist\fishsend.exe" | Select-Object FullName, Length
Get-Item "$ws\dist\YYsend.exe" | Select-Object FullName, Length
