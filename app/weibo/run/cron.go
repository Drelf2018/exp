package run

import (
	"context"
	"fmt"

	cron "github.com/netresearch/go-cron"
	"github.com/sirupsen/logrus"
)

// recoverJob implements Job and JobWithContext for the Recover wrapper.
type recoverJob struct {
	inner  cron.Job
	logger *logrus.Logger
}

// error 记录定时任务的错误或 panic：错误实现 Name() string 时以它作为日志消息
// （*ErrorWithMsg 的提示文本），否则消息为 "panic"。
func (r *recoverJob) error(ctx context.Context, rv any) {
	err, ok := rv.(error)
	if !ok {
		err = fmt.Errorf("%v", rv)
	}

	entry := r.logger.WithError(err)
	if namer, ok := err.(interface{ Name() string }); ok {
		entry.Error(namer.Name())
	} else {
		entry.Error("panic")
	}
	// Re-panic in workflow context so the workflow engine
	// correctly detects the failure. The scheduler's
	// startJobWithExecution catches the panic and routes it
	// to the workflow state machine without crashing.
	if cron.WorkflowExecutionID(ctx) != "" {
		panic(rv)
	}
}

// Run implements Job by delegating to RunWithContext with context.Background().
func (r *recoverJob) Run() {
	r.RunWithContext(context.Background())
}

// RunWithContext implements JobWithContext, propagating ctx to the inner job.
func (r *recoverJob) RunWithContext(ctx context.Context) {
	defer func() {
		if rv := recover(); rv != nil {
			r.error(ctx, rv)
		}
	}()
	if ej, ok := r.inner.(cron.ErrorJob); ok {
		if err := ej.RunE(); err != nil {
			r.error(ctx, err)
		}
	} else if jc, ok := r.inner.(cron.JobWithContext); ok {
		jc.RunWithContext(ctx)
	} else {
		r.inner.Run()
	}
}

// Recover 返回一个 JobWrapper，把任务的错误或 panic 交给 logger 记录，
func Recover(logger *logrus.Logger) cron.JobWrapper {
	return func(j cron.Job) cron.Job {
		return &recoverJob{inner: j, logger: logger}
	}
}

// ErrorWithMsg 把提示文本附加到错误上。
type ErrorWithMsg struct {
	Msg string
	Err error
}

func (e *ErrorWithMsg) Name() string {
	return e.Msg
}

func (e *ErrorWithMsg) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return ""
}

func (e *ErrorWithMsg) Unwrap() error {
	return e.Err
}

// ErrorJob 给一个 cron.ErrorJob 包上提示文本。
type ErrorJob struct {
	Name string
	Job  cron.ErrorJob
}

func (j ErrorJob) RunE() error {
	err := j.Job.RunE()
	if err != nil {
		return &ErrorWithMsg{Msg: j.Name, Err: err}
	}
	return nil
}

func (j ErrorJob) Run() {
	if err := j.RunE(); err != nil {
		panic(err)
	}
}
