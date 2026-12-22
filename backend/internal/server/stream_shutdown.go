package server

import (
	"context"
	"net/http"
	"sync/atomic"
)

// A worker retiring during a blue-green reload closes its listener before
// accepted requests finish. Only a full stop should interrupt Claude metering.
type streamShutdown struct {
	retiring atomic.Bool
	signal   context.Context
	cancel   context.CancelFunc
}

func (s *streamShutdown) bind(server *http.Server, callbacks *[]func()) context.Context {
	s.signal, s.cancel = context.WithCancel(context.Background())
	stop := func() {
		if !s.retiring.Load() {
			s.cancel()
		}
	}
	*callbacks = append([]func(){stop}, (*callbacks)...)
	server.RegisterOnShutdown(stop)
	return s.signal
}

func (s *streamShutdown) holdForReload(preempt, force <-chan struct{}) func() {
	s.retiring.Store(true)
	go func() {
		select {
		case <-s.signal.Done():
			return
		case <-preempt:
		case <-force:
		}
		s.cancel()
	}()
	return s.cancel
}
