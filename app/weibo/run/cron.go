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

func (r *recoverJob) error(ctx context.Context, rv any) {
	var entry *logrus.Entry
	if err, ok := rv.(error); ok {
		entry = r.logger.WithError(err)
	} else {
		entry = r.logger.WithError(fmt.Errorf("%v", rv))
	}
	if namer, ok := r.inner.(interface{ Name() string }); ok {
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

func Recover(logger *logrus.Logger) cron.JobWrapper {
	return func(j cron.Job) cron.Job {
		return &recoverJob{inner: j, logger: logger}
	}
}
