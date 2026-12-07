package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

func wait(t *testing.T, m *Manager, id string) string {
	t.Helper()
	for i := 0; i < 200; i++ {
		r, _ := m.Get(id, 0)
		if r.Job.State != "running" {
			return r.Job.State
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return ""
}

func TestJobs(t *testing.T) {
	m := New(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	release := make(chan struct{})
	var doneErr error
	j, err := m.Start("install", "install:x", "Cài x", func(ctx context.Context, log Log) error {
		log.Printf("step %d", 1)
		log.Write([]byte("line a\nline b\n"))
		<-release
		return nil
	}, func(err error) { doneErr = err })
	if err != nil || j.State != "running" {
		t.Fatalf("start: %+v %v", j, err)
	}
	if _, err := m.Start("install", "install:x", "again", func(context.Context, Log) error { return nil }, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("second job with the same key: %v", err)
	}
	close(release)
	if st := wait(t, m, j.ID); st != "done" || doneErr != nil {
		t.Fatalf("state %s, done err %v", st, doneErr)
	}
	r, ok := m.Get(j.ID, 1)
	if !ok || len(r.Lines) != 3 || r.Lines[0] != "line a" || r.Next != 4 {
		t.Fatalf("log from 1: %+v", r)
	}
	if l := m.Latest("install:x"); l == nil || l.ID != j.ID {
		t.Fatal("latest")
	}

	f, _ := m.Start("x", "k2", "fails", func(context.Context, Log) error { return errors.New("boom") }, nil)
	if st := wait(t, m, f.ID); st != "failed" {
		t.Fatalf("failing job: %s", st)
	}
	r, _ = m.Get(f.ID, 0)
	if r.Job.Error != "boom" {
		t.Fatalf("error: %+v", r.Job)
	}
	p, _ := m.Start("x", "k3", "panics", func(context.Context, Log) error { panic("oops") }, nil)
	if st := wait(t, m, p.ID); st != "failed" {
		t.Fatalf("panicking job: %s", st)
	}
	if _, ok := m.Get("nope", 0); ok {
		t.Fatal("unknown job found")
	}
}
