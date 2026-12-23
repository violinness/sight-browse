//go:build windows

// Sight Browse Windows 原生安装器：单文件 exe，内嵌主程序，双击即安装。
// 编译: GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui" -o sight-browse-setup.exe
package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

//go:embed assets/sight-browse.exe
var payload []byte

// guiPayload 是无控制台的桌面启动器：快捷方式指向它，双击不会出现终端窗口。
//go:embed assets/SightBrowse.exe
var guiPayload []byte

// 由构建脚本通过 -ldflags "-X main.version=<engine/runtime.go 中的 appVersion>" 注入。
var version = "dev"

var user32 = syscall.NewLazyDLL("user32.dll")
var procMessageBox = user32.NewProc("MessageBoxW")
var procShellExecute = user32.NewProc("ShellExecuteW")

const (
	mbOK       = 0x00000000
	mbOKCancel = 0x00000001
	mbYesNo    = 0x00000004
	mbIconInfo = 0x00000040
	mbIconErr  = 0x00000010
	idOK       = 1
	idYes      = 6
)

func messageBox(text, caption string, flags uint32) int32 {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(caption)
	r, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), uintptr(flags))
	return int32(r)
}

func openWithShell(file, params string) {
	f, _ := syscall.UTF16PtrFromString(file)
	op, _ := syscall.UTF16PtrFromString("open")
	var par uintptr
	if params != "" {
		if p, err := syscall.UTF16PtrFromString(params); err == nil {
			par = uintptr(unsafe.Pointer(p))
		}
	}
	procShellExecute.Call(0, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(f)), par, 0, 1)
}

func fail(title string, err error) {
	messageBox("安装失败: "+err.Error(), title, mbOK|mbIconErr)
}

func localAppData() string {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "AppData", "Local")
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// writePayload 安全地覆盖可能正在运行的可执行文件：
// 先写临时文件，直接替换失败（旧进程占用）时把旧文件改名让位，再放置新文件。
// Windows 允许重命名正在运行的 exe，但不允许覆盖/删除它。
func writePayload(dst string, data []byte) error {
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, data, 0755); err != nil {
		return err
	}
	_ = os.Remove(dst + ".old") // 上次安装遗留（旧进程退出后才可删除），尽力清理
	if err := os.Rename(tmp, dst); err == nil {
		return nil
	}
	old := dst + ".old"
	if err := os.Rename(dst, old); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("无法替换 %s（请先关闭正在运行的 Sight Browse 再安装）: %w", filepath.Base(dst), err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Rename(old, dst) // 回滚，避免安装目录缺文件
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func runPowerShell(script string) error {
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func main() {
	title := "Sight Browse " + version + " 安装"
	choice := messageBox(
		"Sight Browse 是给 AI Agent 用的本地浏览器执行引擎。\n\n"+
			"安装将完成：\n"+
			"  • 安装到用户目录并加入 PATH、创建桌面快捷方式\n"+
			"  • 自动注册 MCP（WorkBuddy / Claude / Cursor / Windsurf）\n"+
			"  • 首次启动自动下载 Chromium 运行时（约 300MB，需联网）\n\n"+
			"软件始终以可见窗口运行，也可像普通浏览器一样手动使用。\n\n"+
			"点击「确定」开始安装，或「取消」退出。",
		title, mbOKCancel|mbIconInfo)
	if choice != idOK {
		return
	}

	destDir := filepath.Join(localAppData(), "Programs", "sight-browse")
	if err := os.MkdirAll(destDir, 0755); err != nil {
		fail(title, err)
		return
	}
	exe := filepath.Join(destDir, "sight-browse.exe")
	if err := writePayload(exe, payload); err != nil {
		fail(title, err)
		return
	}
	guiExe := filepath.Join(destDir, "Sight Browse.exe")
	if err := writePayload(guiExe, guiPayload); err != nil {
		fail(title, err)
		return
	}

	// 加入用户 PATH + 创建桌面与开始菜单快捷方式
	setupPS := fmt.Sprintf(`
$d = %s
$gui = %s
$p = [Environment]::GetEnvironmentVariable('Path','User')
if (-not $p) { $p = '' }
$entries = @($p.Split(';') | Where-Object { $_ -ne '' })
if ($entries -notcontains $d) {
  $entries = $entries + $d
  [Environment]::SetEnvironmentVariable('Path', ($entries -join ';'), 'User')
}
$ws = New-Object -ComObject WScript.Shell
foreach ($folder in @('Desktop','Programs')) {
  $dir = [Environment]::GetFolderPath($folder)
  if (-not $dir) { continue }
  $lnk = Join-Path $dir 'Sight Browse.lnk'
  $s = $ws.CreateShortcut($lnk)
  $s.TargetPath = $gui
  $s.Arguments = ''
  $s.WorkingDirectory = $d
  $s.IconLocation = "$gui,0"
  $s.Description = 'Sight Browse - AI Agent 浏览器'
  $s.Save()
}
`, psQuote(destDir), psQuote(guiExe))
	if err := runPowerShell(setupPS); err != nil {
		fail(title, err)
		return
	}

	// 执行 install：注册 MCP + 下载浏览器运行时；用 WinForms 进度条提示用户等待。
	// install 的输出重定向到日志：失败时把最后几行带回错误框，而不是只说「初始化失败」。
	initPS := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
$log = Join-Path $env:TEMP 'sight-browse-install.log'
$errLog = "$log.err"
Remove-Item $log,$errLog -ErrorAction SilentlyContinue
$p = Start-Process -FilePath %s -ArgumentList 'install' -PassThru -WindowStyle Hidden -RedirectStandardOutput $log -RedirectStandardError $errLog
$f = New-Object System.Windows.Forms.Form
$f.Text = 'Sight Browse 正在安装'
$f.StartPosition = 'CenterScreen'
$f.FormBorderStyle = 'FixedDialog'
$f.Size = New-Object System.Drawing.Size(430,135)
$l = New-Object System.Windows.Forms.Label
$l.Text = '正在下载浏览器运行时并注册 MCP，请保持网络畅通…'
$l.Location = New-Object System.Drawing.Point(20,24)
$l.AutoSize = $true
$f.Controls.Add($l)
$bar = New-Object System.Windows.Forms.ProgressBar
$bar.Style = 'Marquee'
$bar.Location = New-Object System.Drawing.Point(20,68)
$bar.Size = New-Object System.Drawing.Size(380,22)
$f.Controls.Add($bar)
$f.Show()
while (-not $p.HasExited) {
  [System.Windows.Forms.Application]::DoEvents()
  Start-Sleep -Milliseconds 120
}
$f.Close()
if ($p.ExitCode -ne 0) {
  Write-Output "install 退出码: $($p.ExitCode)"
  foreach ($f2 in @($log,$errLog)) {
    if (Test-Path $f2) { Get-Content $f2 -Tail 15 }
  }
}
exit $p.ExitCode
`, psQuote(exe))
	if err := runPowerShell(initPS); err != nil {
		fail(title, fmt.Errorf("初始化失败（可稍后手动运行 sight-browse init 重试）: %w", err))
		return
	}

	done := messageBox(
		fmt.Sprintf("安装完成！\n\n程序: %s\n\n下一步：\n  1. 把 sight-browse-%s-skill.zip 交给你的 Agent\n"+
			"  2. 双击桌面「Sight Browse」打开可见浏览器窗口\n"+
			"  3. 重启 Agent / MCP 客户端后即可直接调用\n\n是否现在打开浏览器？",
			guiExe, version),
		title, mbYesNo|mbIconInfo)
	if done == idYes {
		openWithShell(guiExe, "")
	}
}
