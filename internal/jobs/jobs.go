// Package jobs runs work that takes longer than an HTTP request may stay
// open (installing a service, dumping a database) in the background, and
// keeps its log so the page can follow it.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

const (
	maxLines = 5000
	keepDone = 50
	// Timeout bounds every job; an apt install over a slow mirror is the
	// longest thing the panel does.
	Timeout = 30 * time.Minute
)

// ErrBusy means a job of the same kind on the same target is running.
var ErrBusy = errors.New("đang có một tác vụ cùng loại chạy, hãy đợi nó xong")

type job struct {
	mu    sync.Mutex
	info  rpc.Job
	key   string
	lines []string
}

// Log is what a job function writes progress to.
type Log interface {
	Printf(format string, a ...any)
	// Write takes raw command output; it is split into lines.
	Write(p []byte) (int, error)
}

func (j *job) Printf(format string, a ...any) { j.add(fmt.Sprintf(format, a...)) }

func (j *job) Write(p []byte) (int, error) {
	for _, l := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		j.add(l)
	}
	return len(p), nil
}

func (j *job) add(line string) {
	line = validate.Clip(strings.TrimRight(line, "\r"), 1000)
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.lines) >= maxLines {
		j.lines = append(j.lines[:maxLines/2], "… (bớt bớt log)")
	}
	j.lines = append(j.lines, line)
}

// Manager holds the jobs of this process.
type Manager struct {
	mu    sync.Mutex
	jobs  map[string]*job
	order []string
	ctx   context.Context
	log   *slog.Logger
	now   func() time.Time
}

func New(ctx context.Context, log *slog.Logger) *Manager {
	return &Manager{jobs: map[string]*job{}, ctx: ctx, log: log, now: time.Now}
}

// Start runs fn in the background. key identifies what it works on
// ("install:mariadb"); a second job with the same key is refused while the
// first runs. done, if not nil, runs after fn with its error.
func (m *Manager) Start(kind, key, title string, fn func(ctx context.Context, log Log) error, done func(error)) (rpc.Job, error) {
	m.mu.Lock()
	for _, j := range m.jobs {
		j.mu.Lock()
		busy := j.key == key && j.info.State == "running"
		j.mu.Unlock()
		if busy {
			m.mu.Unlock()
			return rpc.Job{}, ErrBusy
		}
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	j := &job{key: key, info: rpc.Job{
		ID: hex.EncodeToString(b[:]), Kind: kind, Title: title, State: "running", Started: m.now().Unix(),
	}}
	m.jobs[j.info.ID] = j
	m.order = append(m.order, j.info.ID)
	m.trim()
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(m.ctx, Timeout)
		defer cancel()
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("lỗi nội bộ: %v", r)
				}
			}()
			err = fn(ctx, j)
		}()
		j.mu.Lock()
		j.info.Finished = m.now().Unix()
		if err != nil {
			j.info.State, j.info.Error = "failed", validate.Clip(err.Error(), 2000)
		} else {
			j.info.State = "done"
		}
		j.mu.Unlock()
		if err != nil {
			j.add("THẤT BẠI: " + err.Error())
			m.log.Warn("job failed", "kind", kind, "key", key, "err", err)
		} else {
			j.add("Hoàn tất.")
		}
		if done != nil {
			done(err)
		}
	}()
	return j.snapshot(), nil
}

// trim forgets old finished jobs. Caller holds m.mu.
func (m *Manager) trim() {
	for len(m.order) > keepDone {
		id := m.order[0]
		j := m.jobs[id]
		j.mu.Lock()
		running := j.info.State == "running"
		j.mu.Unlock()
		if running {
			return
		}
		delete(m.jobs, id)
		m.order = m.order[1:]
	}
}

func (j *job) snapshot() rpc.Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.info
}

// Get returns a job and its log lines from index after on.
func (m *Manager) Get(id string, after int) (rpc.JobResp, bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return rpc.JobResp{}, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if after < 0 || after > len(j.lines) {
		after = 0
	}
	lines := append([]string{}, j.lines[after:]...)
	return rpc.JobResp{Job: j.info, Lines: lines, Next: len(j.lines)}, true
}

// Latest returns the newest job with this key, if any.
func (m *Manager) Latest(key string) *rpc.Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.order) - 1; i >= 0; i-- {
		j := m.jobs[m.order[i]]
		if j.key == key {
			s := j.snapshot()
			return &s
		}
	}
	return nil
}

// Busy reports whether any job is running.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		j.mu.Lock()
		running := j.info.State == "running"
		j.mu.Unlock()
		if running {
			return true
		}
	}
	return false
}
