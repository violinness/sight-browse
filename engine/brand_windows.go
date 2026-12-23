//go:build windows

package main

// Windows 品牌化 Chromium：
// Playwright 缓存的 Chrome for Testing 启动后任务栏/窗口显示的是谷歌图标。
// 这里把浏览器目录硬链接克隆到 ~/.sight-browse/browser/SightBrowse，复制一份 chrome.exe
// 并用 Win32 资源 API 把其中的图标资源组替换为内置的项目图标（不改动原缓存），
// 再用这份克隆启动，窗口/任务栏即显示 Sight Browse 的 logo。

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

//go:embed assets/AppIcon.ico
var appIconICO []byte

const (
	winRTIcon      = 3
	winRTGroupIcon = 14
)

var (
	procBeginUpdateResourceW   = syscall.NewLazyDLL("kernel32.dll").NewProc("BeginUpdateResourceW")
	procUpdateResourceW        = syscall.NewLazyDLL("kernel32.dll").NewProc("UpdateResourceW")
	procEndUpdateResourceW     = syscall.NewLazyDLL("kernel32.dll").NewProc("EndUpdateResourceW")
	procEnumResourceNamesW     = syscall.NewLazyDLL("kernel32.dll").NewProc("EnumResourceNamesW")
	procEnumResourceLanguagesW = syscall.NewLazyDLL("kernel32.dll").NewProc("EnumResourceLanguagesW")
	procLoadLibraryExW         = syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")
	procFreeLibrary            = syscall.NewLazyDLL("kernel32.dll").NewProc("FreeLibrary")
)

func windowsChromiumExe() string {
	uc, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	root := filepath.Join(uc, "ms-playwright")
	var patterns []string
	if rev := strings.TrimSpace(inspectRuntime().Revision); rev != "" {
		patterns = append(patterns,
			filepath.Join(root, "chromium-"+rev, "chrome-win64", "chrome.exe"),
			filepath.Join(root, "chromium-"+rev, "chrome-win", "chrome.exe"))
	}
	patterns = append(patterns,
		filepath.Join(root, "chromium-*", "chrome-win64", "chrome.exe"),
		filepath.Join(root, "chromium-*", "chrome-win", "chrome.exe"))
	for _, p := range patterns {
		matches, _ := filepath.Glob(p)
		if len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}

func windowsBrandFingerprint(src string) string {
	mod := int64(0)
	if st, err := os.Stat(src); err == nil {
		mod = st.ModTime().UnixNano()
	}
	sum := sha256.Sum256(appIconICO)
	return fmt.Sprintf("win-v1|%s|%d|%x", src, mod, sum[:8])
}

func ensureBrandedBrowserWindows() string {
	src := windowsChromiumExe()
	if src == "" {
		return ""
	}
	root := filepath.Join(configDir(), "browser")
	fp := windowsBrandFingerprint(src)
	// 目录名带上指纹：Windows 按「路径」缓存图标，路径不变时即使 exe 内容已更新，
	// 任务栏仍可能显示旧图标。指纹变化 = 新路径 = 强制重新读取图标。
	dstDir := filepath.Join(root, "SightBrowse-"+fingerprintTag(fp))
	dstExe := filepath.Join(dstDir, "chrome.exe")
	marker := filepath.Join(dstDir, ".source")
	if pathExists(dstExe) && fileHasContent(marker, fp) {
		return dstExe
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return ""
	}
	tmp := filepath.Join(root, ".SightBrowse.build")
	_ = os.RemoveAll(tmp)
	if err := cloneDirHardlink(filepath.Dir(src), tmp, "chrome.exe"); err != nil {
		fmt.Fprintln(os.Stderr, "品牌化 Chromium 克隆失败，回退原版浏览器:", err)
		_ = os.RemoveAll(tmp)
		return ""
	}
	tmpExe := filepath.Join(tmp, "chrome.exe")
	if err := patchWindowsExeIcon(tmpExe, appIconICO); err != nil {
		fmt.Fprintln(os.Stderr, "品牌化 Chromium 图标失败，回退原版浏览器:", err)
		_ = os.RemoveAll(tmp)
		return ""
	}
	// 自检：改写后的 PE 必须仍能作为资源模块加载且包含图标组，避免把损坏的 exe 交给浏览器
	if gs, _, verr := enumWinIconGroups(tmpExe); verr != nil || len(gs) == 0 {
		fmt.Fprintln(os.Stderr, "品牌化 Chromium 图标自检失败，回退原版浏览器:", verr)
		_ = os.RemoveAll(tmp)
		return ""
	}
	_ = os.RemoveAll(dstDir)
	if err := os.Rename(tmp, dstDir); err != nil {
		fmt.Fprintln(os.Stderr, "品牌化 Chromium 目录安装失败，回退原版浏览器:", err)
		_ = os.RemoveAll(tmp)
		return ""
	}
	_ = os.WriteFile(marker, []byte(fp), 0600)
	cleanupOldBrandDirs(root, filepath.Base(dstDir))
	refreshShellIconCache()
	return dstExe
}

// cleanupOldBrandDirs 删除旧指纹的品牌目录，避免每次升级/缓存变化都遗留一份克隆。
// 正在被占用的旧目录删不掉会失败，忽略即可（下次启动再清理）。
func cleanupOldBrandDirs(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || name == keep {
			continue
		}
		if name == "SightBrowse" || strings.HasPrefix(name, "SightBrowse-") {
			_ = os.RemoveAll(filepath.Join(root, name))
		}
	}
}

// fingerprintTag 取指纹末尾的短哈希，用于目录名。
func fingerprintTag(fp string) string {
	parts := strings.Split(fp, "|")
	tag := parts[len(parts)-1]
	if len(tag) > 12 {
		tag = tag[:12]
	}
	return tag
}

// windowsIconStatus 报告 Windows 上浏览器图标是否已品牌化，供 `sight-browse status` 诊断。
func windowsIconStatus() string {
	if activeBrowserEngine() == "msedge" {
		return "default（Microsoft Edge 内核，使用系统 Edge 图标）"
	}
	src := windowsChromiumExe()
	if src == "" {
		return "default（浏览器运行时未安装，先运行 sight-browse init）"
	}
	fp := windowsBrandFingerprint(src)
	dstExe := filepath.Join(configDir(), "browser", "SightBrowse-"+fingerprintTag(fp), "chrome.exe")
	marker := filepath.Join(filepath.Dir(dstExe), ".source")
	if pathExists(dstExe) && fileHasContent(marker, fp) {
		return "custom (Sight Browse): " + dstExe
	}
	return "default（Chromium 图标；下次启动浏览器时自动品牌化）"
}

var procSHChangeNotify = syscall.NewLazyDLL("shell32.dll").NewProc("SHChangeNotify")

// refreshShellIconCache 通知资源管理器图标关联已变化，避免任务栏继续显示缓存里的旧图标。
func refreshShellIconCache() {
	const shcneAssocChanged = 0x08000000
	procSHChangeNotify.Call(shcneAssocChanged, 0, 0, 0)
}

// cloneDirHardlink 把 srcDir 克隆到 dstDir：同一磁盘优先硬链接（不占额外空间），
// skipLink 指定的文件改为独立复制（需要原地改资源）。
func cloneDirHardlink(srcDir, dstDir, skipLink string) error {
	return filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dstDir, 0700)
		}
		dst := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0700)
		}
		if strings.EqualFold(rel, skipLink) {
			return copyFileWin(path, dst)
		}
		if err := os.Link(path, dst); err == nil {
			return nil
		}
		return copyFileWin(path, dst)
	})
}

func copyFileWin(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

type icoImage struct {
	w, h, colors byte
	planes       uint16
	bitCount     uint16
	data         []byte
}

func parseICO(ico []byte) ([]icoImage, error) {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 {
		return nil, fmt.Errorf("非法的 ICO 文件头")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:6]))
	if n == 0 || len(ico) < 6+16*n {
		return nil, fmt.Errorf("ICO 目录不完整")
	}
	out := make([]icoImage, 0, n)
	for i := 0; i < n; i++ {
		off := 6 + 16*i
		sz := int(binary.LittleEndian.Uint32(ico[off+8 : off+12]))
		imgOff := int(binary.LittleEndian.Uint32(ico[off+12 : off+16]))
		if sz <= 0 || imgOff < 0 || imgOff+sz > len(ico) {
			return nil, fmt.Errorf("ICO 图像越界")
		}
		out = append(out, icoImage{
			w: ico[off], h: ico[off+1], colors: ico[off+2],
			planes:   binary.LittleEndian.Uint16(ico[off+4 : off+6]),
			bitCount: binary.LittleEndian.Uint16(ico[off+6 : off+8]),
			data:     ico[imgOff : imgOff+sz],
		})
	}
	return out, nil
}

// enumWinIconGroups 枚举 PE 中的 RT_GROUP_ICON 资源组及其语言。
func enumWinIconGroups(path string) ([]uint16, map[uint16][]uint16, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, nil, err
	}
	h, _, e := procLoadLibraryExW.Call(uintptr(unsafe.Pointer(p)), 0, 0x2) // LOAD_LIBRARY_AS_DATAFILE
	if h == 0 {
		return nil, nil, fmt.Errorf("LoadLibraryEx: %v", e)
	}
	defer procFreeLibrary.Call(h)

	var ids []uint16
	cbNames := syscall.NewCallback(func(hmod, typ, name, lparam uintptr) uintptr {
		if name < 0x10000 {
			ids = append(ids, uint16(name))
		}
		return 1
	})
	r, _, e := procEnumResourceNamesW.Call(h, winRTGroupIcon, cbNames, 0)
	if r == 0 && len(ids) == 0 {
		return nil, nil, fmt.Errorf("EnumResourceNames: %v", e)
	}

	langs := make(map[uint16][]uint16, len(ids))
	for _, id := range ids {
		var ls []uint16
		cbLang := syscall.NewCallback(func(hmod, typ, name, lang, lparam uintptr) uintptr {
			ls = append(ls, uint16(lang))
			return 1
		})
		_, _, _ = procEnumResourceLanguagesW.Call(h, winRTGroupIcon, uintptr(id), cbLang, 0)
		langs[id] = ls
	}
	return ids, langs, nil
}

// patchWindowsExeIcon 用 Win32 资源更新 API 替换 exe 的所有图标资源组。
func patchWindowsExeIcon(exePath string, ico []byte) error {
	imgs, err := parseICO(ico)
	if err != nil {
		return err
	}
	groups, langs, err := enumWinIconGroups(exePath)
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		return fmt.Errorf("chrome.exe 中未找到图标资源组")
	}
	p, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	h, _, e := procBeginUpdateResourceW.Call(uintptr(unsafe.Pointer(p)), 0)
	if h == 0 {
		return fmt.Errorf("BeginUpdateResource: %v", e)
	}
	finished := false
	abort := func() {
		if !finished {
			procEndUpdateResourceW.Call(h, 1)
		}
	}
	defer abort()

	for gi, gid := range groups {
		ls := langs[gid]
		if len(ls) == 0 {
			ls = []uint16{0}
		}
		for _, lang := range ls {
			newIDs := make([]uint16, len(imgs))
			for j, im := range imgs {
				newID := uint16(0x4000 + gi*32 + j)
				newIDs[j] = newID
				ptr := uintptr(0)
				if len(im.data) > 0 {
					ptr = uintptr(unsafe.Pointer(&im.data[0]))
				}
				r, _, e := procUpdateResourceW.Call(h, winRTIcon, uintptr(newID), uintptr(lang), ptr, uintptr(len(im.data)))
				if r == 0 {
					return fmt.Errorf("UpdateResource(icon %d): %v", newID, e)
				}
			}
			group := make([]byte, 6+14*len(imgs))
			binary.LittleEndian.PutUint16(group[2:4], 1)
			binary.LittleEndian.PutUint16(group[4:6], uint16(len(imgs)))
			for j, im := range imgs {
				off := 6 + 14*j
				group[off] = im.w
				group[off+1] = im.h
				group[off+2] = im.colors
				group[off+3] = 0
				binary.LittleEndian.PutUint16(group[off+4:off+6], im.planes)
				binary.LittleEndian.PutUint16(group[off+6:off+8], im.bitCount)
				binary.LittleEndian.PutUint32(group[off+8:off+12], uint32(len(im.data)))
				binary.LittleEndian.PutUint16(group[off+12:off+14], newIDs[j])
			}
			r, _, e := procUpdateResourceW.Call(h, winRTGroupIcon, uintptr(gid), uintptr(lang),
				uintptr(unsafe.Pointer(&group[0])), uintptr(len(group)))
			if r == 0 {
				return fmt.Errorf("UpdateResource(group %d): %v", gid, e)
			}
		}
	}
	r, _, e := procEndUpdateResourceW.Call(h, 0)
	if r == 0 {
		return fmt.Errorf("EndUpdateResource: %v", e)
	}
	finished = true
	return nil
}
