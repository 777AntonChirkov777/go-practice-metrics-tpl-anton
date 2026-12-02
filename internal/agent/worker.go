package agent

import (
	"context"
	"time"

	"practice/internal/logger"
	"practice/internal/model"

	"go.uber.org/zap"
)

func (a *Agent) runDispatcher(ctx context.Context) {
	defer a.wg.Done()
	defer close(a.jobs)

	ticker := time.NewTicker(a.reportInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if ctx.Err() == nil {
				a.dispatch()
			}
		case <-ctx.Done():
			a.flush()
			return
		}
	}
}

func (a *Agent) flush() {
	a.collectors.Wait()

	if batch := a.finalSnapshot(); len(batch) > 0 {
		a.enqueue(batch)
	}
}

func (a *Agent) dispatch() bool {
	batch := a.snapshot()
	if len(batch) == 0 {
		return false
	}

	return a.enqueue(batch)
}

func (a *Agent) enqueue(batch []model.Metrics) bool {
	a.undelivered.Add(1)

	select {
	case a.jobs <- batch:
		return true
	default:
	}

	logger.Log.Info("report waiting: all workers are busy",
		zap.Int("metrics", len(batch)),
		zap.Int("rate_limit", a.rateLimit))

	select {
	case a.jobs <- batch:
		return true
	case <-a.sendCtx.Done():
		return false
	}
}

func (a *Agent) runWorker(ctx context.Context) {
	defer a.wg.Done()

	for {
		select {
		case batch, ok := <-a.jobs:
			if !ok {
				return
			}
			if err := a.sendBatch(ctx, batch); err == nil || a.runCtx.Err() == nil {
				a.undelivered.Add(-1)
			}
		case <-ctx.Done():
			return
		}
	}
}
