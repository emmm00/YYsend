# Build the Android debug APK and copy it to dist/FishSend.apk
$ErrorActionPreference = "Stop"
$ws = Split-Path -Parent $PSScriptRoot   # fishsend/

# 工具链已搬到系统位置（2026-12-26）：
#   JDK 17 -> C:\Tools\jdk-17.0.21+9（JAVA_HOME / PATH）
#   Android SDK -> C:\Android\Sdk（ANDROID_HOME / ANDROID_SDK_ROOT / PATH）
#   Gradle 8.9 -> C:\Gradle\gradle-8.9（GRADLE_HOME / PATH）
# 缓存用默认位置：Gradle -> %USERPROFILE%\.gradle，Android 用户目录 -> %USERPROFILE%\.android
# 这里只做「环境变量优先、缺失时回退新路径」，不覆盖 GRADLE_USER_HOME / ANDROID_USER_HOME。
$javaHome = if ($env:JAVA_HOME) { $env:JAVA_HOME } else { "C:\Tools\jdk-17.0.21+9" }
$androidHome = if ($env:ANDROID_HOME) { $env:ANDROID_HOME } else { "C:\Android\Sdk" }
$gradleHome = if ($env:GRADLE_HOME) { $env:GRADLE_HOME } else { "C:\Gradle\gradle-8.9" }
$gradle = Join-Path $gradleHome "bin\gradle.bat"
if (-not (Test-Path (Join-Path $javaHome "bin\java.exe"))) { throw "JDK not found: $javaHome" }
if (-not (Test-Path $gradle)) { throw "Gradle not found: $gradle" }
if (-not (Test-Path (Join-Path $androidHome "platform-tools\adb.exe"))) { throw "Android SDK not found: $androidHome" }
$env:JAVA_HOME = $javaHome
$env:ANDROID_HOME = $androidHome
$env:ANDROID_SDK_ROOT = $androidHome
$env:TMP = "$ws\tools\tmp"; $env:TEMP = "$ws\tools\tmp"
$env:PATH = "$javaHome\bin;$gradleHome\bin;$androidHome\platform-tools;$env:PATH"
New-Item -ItemType Directory -Force -Path "$ws\tools\tmp","$ws\dist" | Out-Null
Set-Location "$ws\android"
& $gradle :app:assembleDebug --no-daemon --no-watch-fs --console=plain
if ($LASTEXITCODE -ne 0) { throw "gradle build failed: $LASTEXITCODE" }
$apk = "$ws\android\app\build\outputs\apk\debug\app-debug.apk"
Copy-Item $apk "$ws\dist\FishSend.apk" -Force
Copy-Item $apk "$ws\dist\YYsend.apk" -Force
Get-Item "$ws\dist\FishSend.apk" | Select-Object FullName, Length
Get-Item "$ws\dist\YYsend.apk" | Select-Object FullName, Length
