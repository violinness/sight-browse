# sight-browse 轻量命令行安装 (Windows)
# 推荐直接双击 sight-browse-1.2.0-setup.exe 原生安装器。
# 用法：PowerShell 执行：
#   powershell -ExecutionPolicy Bypass -File install-windows.ps1

Write-Host "== sight-browse 安装 (Windows) =="

$source = Join-Path $PSScriptRoot "sight-browse-windows.exe"
$destDir = "$env:LOCALAPPDATA\Programs\sight-browse"
New-Item -ItemType Directory -Force -Path $destDir | Out-Null
$dest = Join-Path $destDir "sight-browse.exe"
Copy-Item $source $dest -Force
Write-Host "✓ 已安装到 $dest"

# 加入用户 PATH
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*$destDir*") {
    [Environment]::SetEnvironmentVariable("Path", "$userPath;$destDir", "User")
    Write-Host "✓ 已加入用户 PATH（重开终端生效）"
}

# 幂等完成 MCP、首次浏览器运行时下载（不会自动写入 Agent 的 skills 目录）
& $dest install
