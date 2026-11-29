package sync

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Scheduler führt einen Job beim Start, danach im festen Abstand und auf
// Anfrage aus. Alle Läufe geschehen in der Goroutine von Run, deshalb laufen
// nie zwei gleichzeitig.
type Scheduler struct {
	job      Job
	interval time.Duration
	log      *slog.Logger
	kick     chan struct{}
	running  atomic.Bool
}

// NewScheduler liefert einen Scheduler; Run startet ihn.
func NewScheduler(job Job, interval time.Duration, log *slog.Logger) *Scheduler {
	return &Scheduler{job: job, interval: interval, log: log, kick: make(chan struct{}, 1)}
}

// Run läuft, bis ctx endet. Der erste Lauf beginnt sofort. Der Abstand zählt
// ab dem Ende des letzten Laufs, auch nach einem angeforderten; so steht der
// nächste Termin beim Ende jedes Laufs fest und lässt sich loggen.
func (s *Scheduler) Run(ctx context.Context) {
	reason := "start"
	for {
		s.runOnce(ctx, reason)
		timer := time.NewTimer(s.interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			reason = "schedule"
		case <-s.kick:
			timer.Stop()
			reason = "request"
		}
	}
}

// Trigger fordert einen Lauf an. Läuft schon einer oder wartet einer,
// kommt ErrBusy zurück.
func (s *Scheduler) Trigger() error {
	if s.running.Load() {
		return ErrBusy
	}
	select {
	case s.kick <- struct{}{}:
		return nil
	default:
		return ErrBusy
	}
}

// Running meldet, ob gerade ein Lauf stattfindet.
func (s *Scheduler) Running() bool { return s.running.Load() }

func (s *Scheduler) runOnce(ctx context.Context, reason string) {
	if ctx.Err() != nil {
		return
	}
	s.running.Store(true)
	defer s.running.Store(false)
	s.log.Info("sync started", "reason", reason)
	res, err := s.job.Run(ctx)
	if err != nil && ctx.Err() != nil {
		s.log.Warn("sync stopped", "reason", reason, "err", err)
		return
	}
	next := time.Now().Add(s.interval).UTC().Format(time.RFC3339)
	if err != nil {
		s.log.Error("sync failed", "reason", reason, "err", err, "next_run", next,
			"hint", "domains.json could not be read or written, or the pages could not be rendered; check that the /data volume is writable and not full")
		return
	}
	level := slog.LevelInfo
	if res.Failed() > 0 {
		level = slog.LevelWarn
	}
	s.log.Log(ctx, level, "sync finished", "reason", reason, "accounts", len(res.Accounts), "failed", res.Failed(), "domains", res.Domains,
		"duration_ms", res.Finished.Sub(res.Started).Milliseconds(), "next_run", next)
}
