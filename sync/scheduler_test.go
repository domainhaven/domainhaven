package sync

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	gosync "sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// blockingJob zählt Läufe und hält jeden an, bis release etwas sendet.
type blockingJob struct {
	runs    atomic.Int32
	active  atomic.Int32
	overlap atomic.Bool
	started chan struct{}
	release chan struct{}
}

func newBlockingJob() *blockingJob {
	return &blockingJob{started: make(chan struct{}, 10), release: make(chan struct{})}
}

func (j *blockingJob) Run(ctx context.Context) (Result, error) {
	if j.active.Add(1) > 1 {
		j.overlap.Store(true)
	}
	defer j.active.Add(-1)
	j.runs.Add(1)
	j.started <- struct{}{}
	select {
	case <-j.release:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	return Result{}, nil
}

func waitFor(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSchedulerRunsAtStartAndRefusesConcurrentTrigger(t *testing.T) {
	t.Parallel()
	// Arrange
	job := newBlockingJob()
	s := NewScheduler(job, time.Hour, discard())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	waitFor(t, job.started)

	// Act
	err := s.Trigger()

	// Assert
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("Trigger during run = %v", err)
	}
	job.release <- struct{}{}
}

func TestSchedulerRunsOnTriggerOnceIdle(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		job := newBlockingJob()
		s := NewScheduler(job, time.Hour, discard())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go s.Run(ctx)
		waitFor(t, job.started)
		job.release <- struct{}{}
		// Wait kehrt zurück, sobald Run nach dem Lauf wieder auf Timer oder
		// Anfrage wartet
		synctest.Wait()

		// Act
		err := s.Trigger()

		// Assert
		if err != nil {
			t.Fatalf("Trigger = %v", err)
		}
		// Die Uhr der Bubble springt nach fünf Sekunden, lange vor dem
		// Termin in einer Stunde: ein Lauf vorher kam von der Anfrage
		waitFor(t, job.started)
		job.release <- struct{}{}
		if job.runs.Load() != 2 || job.overlap.Load() {
			t.Errorf("runs = %d, overlap = %v", job.runs.Load(), job.overlap.Load())
		}
	})
}

func TestSchedulerRunsAtInterval(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange: die Uhr der Bubble springt zum nächsten Termin, sobald alle
		// warten
		job := newBlockingJob()
		s := NewScheduler(job, time.Hour, discard())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()

		// Act
		go s.Run(ctx)
		for range 3 {
			<-job.started
			job.release <- struct{}{}
		}

		// Assert: der erste Lauf beim Start, dann einer je Stunde
		if job.overlap.Load() {
			t.Error("runs overlapped")
		}
		if elapsed := time.Since(start); elapsed != 2*time.Hour {
			t.Errorf("third run after %v, want 2h", elapsed)
		}
	})
}

func TestSchedulerStopsWithContext(t *testing.T) {
	t.Parallel()
	// Arrange
	job := newBlockingJob()
	s := NewScheduler(job, time.Hour, discard())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, job.started)

	// Act
	cancel()

	// Assert
	waitFor(t, done)
}

func TestSecondTriggerIsBusyWhileOneIsQueued(t *testing.T) {
	t.Parallel()
	// Arrange
	s := NewScheduler(newBlockingJob(), time.Hour, discard())

	// Act
	first := s.Trigger()
	second := s.Trigger()

	// Assert
	if first != nil || !errors.Is(second, ErrBusy) {
		t.Fatalf("first = %v, second = %v", first, second)
	}
}

// syncLog ist ein Logger, dessen Ausgabe der Test nach dem Ende von Run liest.
type syncLog struct {
	mu  gosync.Mutex
	buf strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestSchedulerLogsStartFinishAndNextRun(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange: die Uhr der Bubble steht, solange etwas läuft; next_run
		// ist also genau eine Stunde nach jetzt
		job := newBlockingJob()
		logs := &syncLog{}
		s := NewScheduler(job, time.Hour, slog.New(slog.NewTextHandler(logs, nil)))
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		want := time.Now().Add(time.Hour).UTC().Truncate(time.Second)

		// Act
		go func() { s.Run(ctx); close(done) }()
		waitFor(t, job.started)
		job.release <- struct{}{}
		synctest.Wait()
		cancel()
		waitFor(t, done)

		// Assert
		out := logs.String()
		if !strings.Contains(out, `msg="sync started" reason=start`) || !strings.Contains(out, `msg="sync finished"`) {
			t.Errorf("no start or finish line:\n%s", out)
		}
		_, after, found := strings.Cut(out, "next_run=")
		if !found {
			t.Fatalf("no next_run:\n%s", out)
		}
		next, err := time.Parse(time.RFC3339, strings.Fields(after)[0])
		if err != nil || !next.Equal(want) {
			t.Errorf("next_run = %v (%v), want %v", next, err, want)
		}
	})
}
