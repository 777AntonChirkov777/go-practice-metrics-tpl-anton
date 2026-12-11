package main

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"practice/internal/logger"

	"go.uber.org/zap"
)

type drainableHTTP struct {
	srv    *http.Server
	cancel context.CancelFunc
	conns  sync.WaitGroup
}

func newDrainableHTTP(addr string, handler http.Handler) *drainableHTTP {
	base, cancel := context.WithCancel(context.Background())
	d := &drainableHTTP{cancel: cancel}
	d.srv = &http.Server{
		Addr:        addr,
		Handler:     handler,
		BaseContext: func(net.Listener) context.Context { return base },
		ConnState:   d.trackConn,
	}
	return d
}

func (d *drainableHTTP) trackConn(_ net.Conn, state http.ConnState) {
	switch state {
	case http.StateNew:
		d.conns.Add(1)
	case http.StateClosed, http.StateHijacked:
		d.conns.Done()
	}
}

func (d *drainableHTTP) stop(ctx context.Context, drain time.Duration) {
	defer d.cancel()

	err := d.srv.Shutdown(ctx)
	if err == nil {
		return
	}
	logger.Log.Info("graceful shutdown error", zap.Error(err))

	if err := d.srv.Close(); err != nil {
		logger.Log.Info("http close error", zap.Error(err))
	}
	d.cancel()

	done := make(chan struct{})
	go func() {
		d.conns.Wait()
		close(done)
	}()

	timer := time.NewTimer(drain)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		logger.Log.Info("http handlers did not finish", zap.Duration("drain", drain))
	}
}
