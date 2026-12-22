# sight-browse 一键安装 (Windows)
# 用法：右键 PowerShell "以管理员身份运行" 后执行：
#   powershell -ExecutionPolicy Bypass -File install-windows.ps1

Write-Host "== sight-browse 安装 (Windows) =="

$source = Join-Path $PSScriptRoot "sight-browse-windows.exe"
$destDir = "$env:LOCALAPPDATA\sight-browse"
New-Item -ItemType Directory -Force -Path $destDir | Out-Null
$dest = Join-Path $destDir "sight-browse.exe"
Copy-Item $source $dest -Force
Write-Host "✓ 已安装到 $dest"

# 加入用户 PATH
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*sight-browse*") {
    [Environment]::SetEnvironmentVariable("Path", "$userPath;$destDir", "User")
    Write-Host "✓ 已加入用户 PATH（重开终端生效）"
}

Write-Host "正在下载浏览器运行时（首次，约 150MB）..."
& $dest init

Write-Host ""
Write-Host "完成。接下来："
Write-Host "  sight-browse serve   # 打开 http://localhost:8080/ 看面板"
Write-Host "  sight-browse mcp     # 供 Agent 调用"
Write-Host ""
Write-Host "MCP 配置示例 (Claude Desktop):"
Write-Host "{ `"mcpServers`": { `"sight-browse`": { `"command`": `"$($dest -replace '\\','\\')`", `"args`": [`"mcp`"] } } }"
