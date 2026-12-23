package main

import (
	"fmt"
	"strings"
)

// taskNeedsPageTab 判断任务是否需要预先绑定一个会话标签页。
// 纯标签管理（list/read/open/group）不需要：tab_open 会自己创建目标标签，
// 预先激活会凭空多出一个 about:blank。
func taskNeedsPageTab(steps []Step) bool {
	for _, s := range steps {
		switch s.Action {
		case "tabs", "tabs_read", "tab_open", "tab_group":
			continue
		default:
			return true
		}
	}
	return false
}

// taskStartsPage 判断任务开头是否能建立/切换到页面（新建会话可直接执行），
// 否则新会话上的 click/input 会先新建一个 about:blank 标签再失败。
func taskStartsPage(steps []Step) bool {
	for _, s := range steps {
		switch s.Action {
		case "tabs", "tabs_read", "tab_group":
			continue
		case "navigate", "tab_open", "tab_select", "tab_close":
			return true
		default:
			return false
		}
	}
	return false
}

// taskWantsBinding 判断任务是否应把当前会话设为活跃绑定（列表/读取/分组不改变绑定）。
func taskWantsBinding(steps []Step) bool {
	for _, s := range steps {
		switch s.Action {
		case "tabs", "tabs_read", "tab_group":
			continue
		default:
			return true
		}
	}
	return false
}

// resolveTabIndex 解析 tab_select / tab_close 的目标索引：优先稳定 tab_id，
// 避免 tab-close 后索引重排把另一个标签关掉。
func resolveTabIndex(td TabDriver, s Step) (int, error) {
	id := strings.TrimSpace(s.TabID)
	if id == "" {
		return s.Index, nil
	}
	tabs, err := td.Tabs()
	if err != nil {
		return 0, err
	}
	for _, t := range tabs {
		if strings.EqualFold(t.ID, id) {
			return t.Index, nil
		}
	}
	return 0, fmt.Errorf("未找到标签 id=%s（现有: %s）", id, tabListLine(tabs))
}

// tabListLine 把标签列表压成一行，用于关闭结果与错误提示（* 表示当前会话绑定标签）。
func tabListLine(tabs []TabInfo) string {
	parts := make([]string, 0, len(tabs))
	for _, t := range tabs {
		u := t.URL
		if u == "" {
			u = "about:blank"
		}
		if len(u) > 100 {
			u = u[:97] + "..."
		}
		mark := ""
		if t.Bound {
			mark = "*"
		}
		parts = append(parts, fmt.Sprintf("%d=[%s]%s%s", t.Index, t.ID, mark, u))
	}
	if len(parts) == 0 {
		return "（无）"
	}
	return strings.Join(parts, " | ")
}
