package main

import (
	"strconv"
	"strings"
)

// majorFromVersionText 从版本输出/资源字符串中提取主版本号（如 "151.0.7922.34" → "151"）。
func majorFromVersionText(s string) string {
	for _, f := range strings.Fields(s) {
		if i := strings.IndexByte(f, '.'); i > 0 {
			if _, err := strconv.Atoi(f[:i]); err == nil {
				return f[:i]
			}
		}
	}
	return ""
}
