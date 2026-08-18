package web

import "sync"

// Runtime carries the live state of the background workers to the panel. It is
// written by the workers and read by HTTP handlers, so every access is guarded.
type Runtime struct {
	mu       sync.RWMutex
	telegram WorkerState
}

// WorkerState describes one background worker.
type WorkerState struct {
	// Enabled is false when the worker was never started, usually because it
	// is not configured.
	Enabled bool
	// Detail is a short human readable status line.
	Detail string
	// Err holds the reason the worker stopped, if it did.
	Err string
}

// NewRuntime builds an empty runtime.
func NewRuntime() *Runtime {
	return &Runtime{
		telegram: WorkerState{Detail: "not started"},
	}
}

// SetTelegram records the state of the Telegram worker.
func (r *Runtime) SetTelegram(state WorkerState) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.telegram = state
}

// Telegram returns the state of the Telegram worker.
func (r *Runtime) Telegram() WorkerState {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.telegram
}
