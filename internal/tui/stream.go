package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/engine"
)

// event is one step of a running generation. side is 0 or 1 in compare mode.
type event struct {
	side   int
	status string // non-empty when the phase changes
	server *engine.Server
	delta  engine.Delta
	stats  *engine.Stats
	err    error

	// Only with tools.
	begin  bool      // a further reply starts
	step   *toolStep // a tool call starts
	ask    *ask      // it needs approval
	result *toolStep // the new state and result of the current step
}

// run is a generation in progress.
type run struct {
	ch     chan event
	cancel context.CancelFunc
}

type eventsMsg struct {
	run    *run
	events []event
	closed bool
}

// startRun executes fn in the background. fn reports through emit.
func startRun(fn func(ctx context.Context, emit func(event))) *run {
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{ch: make(chan event, 256), cancel: cancel}
	go func() {
		defer close(r.ch)
		defer cancel()
		fn(ctx, func(e event) { r.ch <- e })
	}()
	return r
}

// next waits for output, batching bursts so the screen redraws ~25 times a second.
func (r *run) next() tea.Cmd {
	return func() tea.Msg {
		m := eventsMsg{run: r}
		e, ok := <-r.ch
		if !ok {
			m.closed = true
			return m
		}
		m.events = append(m.events, e)
		timer := time.After(40 * time.Millisecond)
		for {
			select {
			case e, ok := <-r.ch:
				if !ok {
					m.closed = true
					return m
				}
				m.events = append(m.events, e)
			case <-timer:
				return m
			}
		}
	}
}
