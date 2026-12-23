package main

import (
	"context"
	"fmt"
	"time"
)

// 异步任务队列：长任务在后台排队执行（仍受单窗口串行约束），
// Agent 立即拿到 task_id，随后用 browse_task_status 查询进度与结果，
// 用 browse_task_cancel 请求取消。

const maxAsyncTasks = 50

// AsyncTask 是一个后台任务的公开状态。
type AsyncTask struct {
	ID         string      `json:"task_id"`
	Name       string      `json:"task,omitempty"`
	Status     string      `json:"status"` // queued | running | cancelling | done | failed | cancelled
	StartedAt  string      `json:"started_at,omitempty"`
	FinishedAt string      `json:"finished_at,omitempty"`
	Result     *TaskResult `json:"result,omitempty"`

	cancel context.CancelFunc `json:"-"`
}

func asyncTerminal(status string) bool {
	return status == "done" || status == "failed" || status == "cancelled"
}

// Submit 把任务放进后台队列并立即返回 task_id。任务之间仍按单窗口串行执行。
func (e *Engine) Submit(task Task) string {
	if task.ID == "" {
		task.ID = hashString(mustJSON(task) + fmt.Sprint(time.Now().UnixNano()))
	}
	ctx, cancel := context.WithCancel(context.Background())
	at := &AsyncTask{ID: task.ID, Name: task.Name, Status: "queued", cancel: cancel}

	e.asyncMu.Lock()
	if e.async == nil {
		e.async = map[string]*AsyncTask{}
	}
	// 同一 task_id 重复提交：取消旧任务并复用条目，避免 asyncOrder 出现重复。
	if prev, ok := e.async[task.ID]; ok {
		if prev.cancel != nil {
			prev.cancel()
		}
	} else {
		e.asyncOrder = append(e.asyncOrder, task.ID)
	}
	e.async[task.ID] = at
	// 只保留最近的任务，避免长期运行后无限增长；被淘汰的排队任务一并取消。
	for len(e.asyncOrder) > maxAsyncTasks {
		oldID := e.asyncOrder[0]
		if old, ok := e.async[oldID]; ok && old.cancel != nil {
			old.cancel()
		}
		delete(e.async, oldID)
		e.asyncOrder = e.asyncOrder[1:]
	}
	e.asyncMu.Unlock()

	go func() {
		res := e.ExecuteContext(ctx, task)
		e.asyncMu.Lock()
		at.Result = &res
		at.FinishedAt = time.Now().Format(time.RFC3339)
		switch {
		case ctx.Err() != nil:
			at.Status = "cancelled"
		case res.Success:
			at.Status = "done"
		default:
			at.Status = "failed"
		}
		e.asyncMu.Unlock()
	}()
	return task.ID
}

// markAsyncRunning 在任务真正拿到执行锁开始执行时，把状态从 queued 改为 running。
func (e *Engine) markAsyncRunning(id string) {
	if id == "" {
		return
	}
	e.asyncMu.Lock()
	defer e.asyncMu.Unlock()
	if at, ok := e.async[id]; ok && at.Status == "queued" {
		at.Status = "running"
		at.StartedAt = time.Now().Format(time.RFC3339)
	}
}

// CancelTask 请求取消一个后台任务（排队中或执行中）。
// 返回 (当前状态, 是否找到)。已结束的任务不会改变状态。
func (e *Engine) CancelTask(id string) (string, bool) {
	e.asyncMu.Lock()
	defer e.asyncMu.Unlock()
	at, ok := e.async[id]
	if !ok {
		return "", false
	}
	if asyncTerminal(at.Status) {
		return at.Status, true
	}
	at.Status = "cancelling"
	if at.cancel != nil {
		at.cancel()
	}
	return at.Status, true
}

// AsyncTaskStatus 返回单个任务状态（值拷贝，避免调用方读到半更新状态）。
func (e *Engine) AsyncTaskStatus(id string) (AsyncTask, bool) {
	e.asyncMu.Lock()
	defer e.asyncMu.Unlock()
	at, ok := e.async[id]
	if !ok {
		return AsyncTask{}, false
	}
	cp := *at
	cp.cancel = nil
	return cp, true
}

// AsyncTasks 按提交顺序返回所有后台任务状态（最新在后）。
func (e *Engine) AsyncTasks() []AsyncTask {
	e.asyncMu.Lock()
	defer e.asyncMu.Unlock()
	out := make([]AsyncTask, 0, len(e.asyncOrder))
	for _, id := range e.asyncOrder {
		if at, ok := e.async[id]; ok {
			cp := *at
			cp.cancel = nil
			out = append(out, cp)
		}
	}
	return out
}
