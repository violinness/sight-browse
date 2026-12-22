package main

import (
	"fmt"
	"testing"
)

// 测试编译器：意图识别 + 真实执行 + token 对比
func TestCompilerUsefulness(t *testing.T) {
	// 用 MockDriver 保证测试确定性（真实浏览器已在 MCP 层验证过）
	eng := NewEngine(&MockDriver{})
	c := NewCompiler()
	// 清空 playbook 保证纯规则测试
	c.mu.Lock()
	c.book = map[string]CompiledGoal{}
	c.mu.Unlock()

	cases := []struct {
		goal       string
		wantIntent string
		wantSteps  int
	}{
		{"帮我搜索 MacBook", "search", 4},
		{"搜索一下 iPhone 并看看价格", "search", 5}, // 含"价格"→+extract
		{"查一下 MacBook", "search", 4},
		{"登录，用户名 demo 密码 secret", "login", 5},
		{"search for MacBook", "search", 4},
		{"帮我搜索 MacBook 并打开详情", "search_detail", 5},
	}

	correctIntent := 0
	correctSteps := 0
	totalExecOK := 0
	totalGoalTokens := 0
	totalStepsTokens := 0

	fmt.Println("\n========== 编译器有用性测试 ==========")
	fmt.Printf("%-32s | %-12s | %-6s | %-10s | %s\n", "目标(AI只需说这句)", "识别意图", "步数", "执行", "一句话token vs steps token")
	fmt.Println("----------------------------------------------------------------------------------------------")

	for _, tc := range cases {
		cg := c.Compile(GoalRequest{Goal: tc.goal, SessionID: "test-" + tc.goal})
		intentOK := cg.Intent == tc.wantIntent
		if intentOK {
			correctIntent++
		}
		stepsOK := len(cg.Task.Steps) == tc.wantSteps
		if stepsOK {
			correctSteps++
		}

		// 真实执行编译出的 steps
		res := eng.Execute(cg.Task)
		execOK := res.Success
		if execOK {
			totalExecOK++
		}

		goalTok := estimateTokens(tc.goal)
		stepsTok := estimateTokens(mustJSON(cg.Task.Steps))
		totalGoalTokens += goalTok
		totalStepsTokens += stepsTok

		mark := func(b bool) string {
			if b {
				return "✓"
			}
			return "✗"
		}
		fmt.Printf("%-32s | %-12s | %2d/%2d %s | %s | %3d vs %3d (省%.0f%%)\n",
			trunc(tc.goal, 32), cg.Intent+" "+mark(intentOK),
			len(cg.Task.Steps), tc.wantSteps, mark(stepsOK), mark(execOK),
			goalTok, stepsTok, float64(stepsTok-goalTok)/float64(stepsTok)*100)
	}

	fmt.Println("----------------------------------------------------------------------------------------------")
	fmt.Printf("意图准确率: %d/%d  |  步骤数准确率: %d/%d  |  执行成功率: %d/%d\n",
		correctIntent, len(cases), correctSteps, len(cases), totalExecOK, len(cases))
	fmt.Printf("AI 输出 token: 一句话 %d vs 完整 steps %d → 省 %.0f%%\n",
		totalGoalTokens, totalStepsTokens, float64(totalStepsTokens-totalGoalTokens)/float64(totalStepsTokens)*100)

	// Playbook 二次命中测试
	fmt.Println("\n========== Playbook 操作记忆测试 ==========")
	goal := "帮我搜索 MacBook"
	_ = c.Compile(GoalRequest{Goal: goal, SessionID: "pb1"})       // 首次
	second := c.Compile(GoalRequest{Goal: goal, SessionID: "pb2"}) // 再次
	fmt.Printf("第二次相同目标 source=%s compile_tokens=%d steps=%d\n",
		second.Source, second.CompileTokens, len(second.Task.Steps))
	if second.Source != "playbook" || second.CompileTokens != 0 {
		t.Errorf("playbook 未命中：source=%s tokens=%d", second.Source, second.CompileTokens)
	}
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
