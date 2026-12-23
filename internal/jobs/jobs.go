// Package jobs runs long tasks in the background and lets the UI poll them.
package jobs

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

type Status int

const (
	Running Status = iota
	Done
	Failed
	Cancelled
)

const maxLog = 400

// Job is updated by its worker and read by the UI through View.
type Job struct {
	mu     sync.Mutex
	v      View
	cancel context.CancelFunc
}

// View is a copy of a job's state that is safe to render.
type View struct {
	ID       int
	Title    string
	Step     string
	Progress float64 // 0..1, or negative when unknown
	Status   Status
	Err      string
	Result   string
	Log      []string
	Started  time.Time
	Ended    time.Time
}

func (v View) Elapsed() time.Duration {
	if v.Ended.IsZero() {
		return time.Since(v.Started)
	}
	return v.Ended.Sub(v.Started)
}

func (j *Job) Step(s string, progress float64) {
	j.mu.Lock()
	j.v.Step, j.v.Progress = s, progress
	j.mu.Unlock()
}

func (j *Job) Result(s string) { j.mu.Lock(); j.v.Result = s; j.mu.Unlock() }

func (j *Job) Logf(line string) {
	j.mu.Lock()
	j.v.Log = append(j.v.Log, line)
	if n := len(j.v.Log); n > maxLog {
		j.v.Log = append([]string(nil), j.v.Log[n-maxLog:]...)
	}
	j.mu.Unlock()
}

func (j *Job) View() View {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.v
	v.Log = append([]string(nil), j.v.Log...)
	return v
}

// Manager owns every job of the session.
type Manager struct {
	mu   sync.Mutex
	jobs []*Job
	wg   sync.WaitGroup
}

// Start runs fn in the background. fn must return soon after ctx is cancelled.
func (m *Manager) Start(title string, fn func(ctx context.Context, j *Job) error) *Job {
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	j := &Job{cancel: cancel, v: View{ID: len(m.jobs) + 1, Title: title, Progress: -1, Started: time.Now()}}
	m.jobs = append(m.jobs, j)
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		err := fn(ctx, j)
		j.mu.Lock()
		defer j.mu.Unlock()
		j.v.Ended = time.Now()
		switch {
		case err == nil:
			j.v.Status, j.v.Progress = Done, 1
		case ctx.Err() != nil || errors.Is(err, context.Canceled):
			j.v.Status, j.v.Step = Cancelled, "cancelled"
		default:
			j.v.Status, j.v.Err = Failed, err.Error()
		}
	}()
	return j
}

// Views returns all jobs, newest first.
func (m *Manager) Views() []View {
	m.mu.Lock()
	js := append([]*Job(nil), m.jobs...)
	m.mu.Unlock()
	out := make([]View, 0, len(js))
	for i := len(js) - 1; i >= 0; i-- {
		out = append(out, js[i].View())
	}
	return out
}

// Active reports whether a running job's title starts with prefix.
func (m *Manager) Active(prefix string) bool {
	for _, v := range m.Views() {
		if v.Status == Running && strings.HasPrefix(v.Title, prefix) {
			return true
		}
	}
	return false
}

func (m *Manager) Running() int {
	n := 0
	for _, v := range m.Views() {
		if v.Status == Running {
			n++
		}
	}
	return n
}

func (m *Manager) Cancel(id int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id > 0 && id <= len(m.jobs) {
		m.jobs[id-1].cancel()
	}
}

// Shutdown cancels everything and waits for workers to clean up.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	for _, j := range m.jobs {
		j.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}
