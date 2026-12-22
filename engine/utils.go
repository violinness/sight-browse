package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"unicode"
)

func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// estimateTokens 粗略估算一段文本消耗的 LLM token 数。
// 口径：CJK 字符按 1 token，其余按每 4 个字符约 1 token。
// 对比场景下重要的是相对差异，这个近似足够说明问题。
func estimateTokens(s string) int {
	ascii := 0
	tokens := 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			if ascii >= 4 {
				tokens += ascii / 4
				ascii = 0
			}
			tokens++
		} else {
			ascii++
			if ascii == 4 {
				tokens++
				ascii = 0
			}
		}
	}
	if ascii > 0 {
		tokens++
	}
	return tokens
}

func hashString(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// pct 计算百分比并把结果钳制到 [0, 100]，避免负节省 / 超 100% 的异常指标。
func pct(part, whole int) float64 {
	if whole <= 0 {
		return 0
	}
	v := float64(part) / float64(whole) * 100
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
