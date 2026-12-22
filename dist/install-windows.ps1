# sight-browse 轻量命令行安装 (Windows)
# 推荐直接双击 sight-browse-1.2.2-setup.exe 原生安装器。
# 用法：PowerShell 执行：
#   powershell -ExecutionPolicy Bypass -File install-windows.ps1

Write-Host "== sight-browse 安装 (Windows) =="

$source = (Get-ChildItem -Path $PSScriptRoot -Filter "sight-browse-*-windows.exe" | Select-Object -First 1).FullName
if (-not $source -or -not (Test-Path $source)) {
    Write-Host "未找到同目录的版本化二进制（sight-browse-<版本>-windows.exe），请从 Releases 完整下载。"
    exit 1
}
Write-Host "使用二进制: $(Split-Path $source -Leaf)"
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
