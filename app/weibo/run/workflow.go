package run

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/req/template"
)

// defaultWorkflow 是内置的默认推送工作流：把 env.blog 以 JSON 形式 POST 到博客接口。
//
//go:embed workflow.tmpl
var defaultWorkflow []byte

// EnsureWorkflow 确保工作流文件存在：不存在时把内置的默认工作流写到该路径。
// 返回 true 表示本次新建了默认工作流。
func EnsureWorkflow(path string) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(path, defaultWorkflow, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// Push 加载配置指定的工作流，把博文放进 env.blog 后执行。
//
// 每次推送都重新读取工作流文件，改完文件不用重启托盘；文件不存在时会补写默认工作流。
// 成功时返回各步骤响应体按任务与步骤顺序的拼接（默认工作流只有一个步骤，即推送接口的返回）。
func Push(ctx context.Context, path string, blog *model.Blog) (*template.Workflow, error) {
	if _, err := EnsureWorkflow(path); err != nil {
		return nil, fmt.Errorf("准备工作流失败: %w", err)
	}
	w, err := template.UnmarshalWorkflow(path)
	if err != nil {
		return nil, fmt.Errorf("加载工作流 %q 失败: %w", path, err)
	}
	ctx = context.WithValue(ctx, template.EnvKey, map[string]any{"blog": blog})
	if err := w.Do(ctx, 1); err != nil {
		return nil, fmt.Errorf("执行工作流 %q 失败: %w", path, err)
	}
	return w, nil
}
