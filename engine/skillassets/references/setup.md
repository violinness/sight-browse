# sight-browse 安装与环境配置

当 `sight-browse agent find` 提示找不到命令或返回 `ok: false` 时，说明本机未安装 sight-browse 软件。引导用户完成以下安装。

**不需要 Python / Node 等代码环境**：Skill 的所有命令都是 `sight-browse` 原生二进制子命令（`sight-browse agent ...`），安装软件即可使用。

## 安装软件（一次性）

1. 下载对应平台的安装包/二进制（GitHub Releases）：
   - macOS：`sight-browse-1.4.4-mac.pkg`（通用版，支持 Apple 芯片与 Intel；自动装到 /Applications 并写 /usr/local/bin）
   - Windows：`sight-browse-1.4.4-setup.exe`（原生安装器）
   - Linux：`sight-browse-1.4.4-linux`（裸二进制）

2. macOS 一句安装（推荐，不自动打开）：
   ```bash
   curl -L -o /tmp/sight-browse-1.4.4-mac.pkg https://github.com/violinness/sight-browse/releases/download/v1.4.4/sight-browse-1.4.4-mac.pkg && sudo installer -pkg /tmp/sight-browse-1.4.4-mac.pkg -target /
   ```

3. 首次初始化（下载浏览器运行时，约 150–300MB；安装器与首次打开应用会自动执行）：
   ```bash
   sight-browse init
   ```

4. 验证：
   ```bash
   sight-browse version
   sight-browse agent find
   ```
   应输出 `sight-browse 1.4.4 ...` 与 `{"ok": true, "binary": "..."}`。

## 二进制位置

- macOS：`/usr/local/bin/sight-browse`（应用在 `/Applications/Sight Browse.app`）
- Windows：`%LOCALAPPDATA%\Programs\sight-browse\sight-browse.exe`（已在 PATH 中）
- Linux：放在 PATH 中，如 `~/.local/bin/sight-browse`

若命令不在 PATH，可直接使用绝对路径调用 `agent` 子命令，或把所在目录加入 PATH。

## 常见问题

- **首次启动下载失败**：检查网络；官方 CDN 失败会自动切国内镜像，可稍后运行 `sight-browse init` 重试。
- **macOS 提示"无法打开，来自未知开发者"**：用安装包方式安装会被系统正常放行；裸二进制需 `chmod +x` 或右键打开。
- **Windows PowerShell 无法识别命令**：确认安装目录已加入 PATH，重开终端。
- **浏览器窗口始终可见**：本引擎始终以有头模式运行，无无头模式。任务完成后窗口保持打开，方便查看结果。
- **不需要 Python**：请使用 `sight-browse agent <命令>`，不要依赖 `scripts/sight.py`（仅为旧版兼容保留）。
