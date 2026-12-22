# sight-browse 安装与环境配置

当桥接脚本 `sight.py find` 返回 `ok: false` 时，说明本机未安装 sight-browse 软件。引导用户完成以下安装。

## 安装软件（一次性）

1. 下载对应平台的安装包/二进制（GitHub Releases）：
   - macOS：`sight-browse-1.2.2-mac.pkg`（自动装到 /Applications 并写 /usr/local/bin）或 `sight-browse-1.2.2-mac.dmg`（通用版，支持 Apple 芯片与 Intel）
   - Windows：`sight-browse-1.2.2-setup.exe`（原生安装器）
   - Linux：`sight-browse-1.2.2-linux`（裸二进制）

2. 放到 PATH 目录，例如：
   - macOS/Linux：`~/.local/bin/sight-browse`，并 `chmod +x`
   - Windows：`%LOCALAPPDATA%\sight-browse\sight-browse.exe`，并加入 PATH

3. 首次初始化（下载浏览器运行时，约 150MB）：
   ```bash
   sight-browse init
   ```

4. 验证：`sight-browse version` 应输出 `sight-browse 1.2.2 ...`

## 让桥接脚本找到二进制

脚本按以下顺序查找：
1. 环境变量 `SIGHT_BROWSE_BIN`（绝对路径）
2. PATH 中的 `sight-browse`
3. 常见安装位置（`~/.local/bin/`、`/usr/local/bin/`、`~/sight-browse/`、`%LOCALAPPDATA%\sight-browse\`）

若都不在，设置环境变量：
```bash
export SIGHT_BROWSE_BIN=/绝对路径/sight-browse
```

## 常见问题

- **init 下载失败**：检查网络。首次需联网下载 Chromium，之后离线可用。
- **macOS 提示"无法打开，来自未知开发者"**：`chmod +x sight-browse`，或在系统设置里允许。
- **Windows PowerShell 无法识别命令**：确认已将安装目录加入 PATH，重开终端。
- **浏览器窗口一贯可见**：本引擎始终以有头模式运行，无无头模式。任务完成后窗口保持打开，方便查看结果。
