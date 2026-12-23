package main

import (
	"regexp"
	"strings"
)

// 凭据安全：登录凭据、密码、令牌绝不进入 playbook、Trace 或返回文本。
// 设计原则：在「进入持久化」和「离开引擎」两个边界都做脱敏，双保险。

const redacted = "***"

var (
	// 同时覆盖「密码: xxx」与「密码 xxx」两种自然语言写法，与 detectIntent 提取口径一致。
	// 值部分排除引号/括号/反斜杠等 JSON 结构字符，避免把精简快照 JSON 里的 `"token":"..."` 等
	// 后续语法一起吞掉导致 json.Valid 失败、结构化 final 退化成字符串。
	secretPattern  = regexp.MustCompile(`(?i)(密码|口令|password|passwd|pwd|secret|token|access[_-]?key)\s*[:：=]?\s*([^\s，,。；;!！?？"'\x60\\\[\]{}<>()（）]+)`)
	userAccountRe  = regexp.MustCompile(`(?i)(?:用户名|账号|user|username)\s*[:：=]\s*([^\s，,。；;]+)`)
	secretKeyWords = []string{"密码", "口令", "password", "passwd", "pwd", "secret", "token", "凭据", "credential", "验证码"}
)

// isSensitiveTarget 判断输入/点击目标是否涉及凭据。
func isSensitiveTarget(s string) bool {
	lower := strings.ToLower(s)
	for _, w := range secretKeyWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// collectSecrets 从请求凭据与自然语言目标中收集所有需要脱敏的字面量。
func collectSecrets(req GoalRequest) []string {
	var out []string
	for _, v := range req.Credentials {
		if len(v) >= 2 {
			out = append(out, v)
		}
	}
	for _, m := range secretPattern.FindAllStringSubmatch(req.Goal, -1) {
		if len(m) > 2 && len(m[2]) >= 2 {
			out = append(out, m[2])
		}
	}
	// 用户/账号也一并脱敏，避免账号出现在长期记忆里
	if m := userAccountRe.FindStringSubmatch(req.Goal); len(m) > 1 && len(m[1]) >= 2 {
		out = append(out, m[1])
	}
	return uniqueStrings(out)
}

// collectTaskSecrets 从任务步骤中提取需要脱敏的值。
func collectTaskSecrets(task Task) []string {
	var out []string
	for _, s := range task.Steps {
		if s.Action == "input" && (isSensitiveTarget(s.Target) || isSensitiveTarget(s.Selector)) {
			if len(s.Value) >= 2 {
				out = append(out, s.Value)
			}
		}
		for _, m := range secretPattern.FindAllStringSubmatch(s.Value, -1) {
			if len(m) > 2 && len(m[2]) >= 2 {
				out = append(out, m[2])
			}
		}
	}
	return uniqueStrings(out)
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// redact 把已知凭据字面量与「密码: xxx」形式全部替换为 ***。
func redact(s string, secrets []string) string {
	if s == "" {
		return s
	}
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, redacted)
	}
	s = secretPattern.ReplaceAllString(s, "$1="+redacted)
	return s
}

// sanitizeCompiled 在写入 playbook 前清除一切凭据痕迹。
func sanitizeCompiled(cg CompiledGoal, secrets []string) CompiledGoal {
	cg.Goal = redact(cg.Goal, secrets)
	cg.Explanation = redact(cg.Explanation, secrets)
	cg.Task.Name = redact(cg.Task.Name, secrets)
	for i := range cg.Task.Steps {
		s := &cg.Task.Steps[i]
		s.Value = redact(s.Value, secrets)
		s.Target = redact(s.Target, secrets)
		s.Selector = redact(s.Selector, secrets)
		s.File = redact(s.File, secrets)
		if s.Action == "input" && isSensitiveTarget(s.Target) {
			s.Value = "${credential:redacted}"
		}
	}
	return cg
}

// hasSensitiveMaterial 判断是否包含不应进入长期记忆的内容。
func hasSensitiveMaterial(cg CompiledGoal, secrets []string) bool {
	if len(secrets) > 0 || cg.Intent == "login" || isSensitiveTarget(cg.Goal) {
		return true
	}
	for _, s := range cg.Task.Steps {
		if s.Action == "input" && (isSensitiveTarget(s.Target) || isSensitiveTarget(s.Selector)) {
			return true
		}
	}
	return false
}

// sanitizeTrace 把执行轨迹中所有凭据字面量抹掉。
func sanitizeTrace(trace []StepResult, secrets []string) {
	for i := range trace {
		sr := &trace[i]
		sr.Detail = redact(sr.Detail, secrets)
		sr.Error = redact(sr.Error, secrets)
		sr.Target = redact(sr.Target, secrets)
		if sr.Locate != nil {
			sr.Locate.Matched = redact(sr.Locate.Matched, secrets)
		}
	}
}
