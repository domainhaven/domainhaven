package registrar

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// RequestAllowance ist die Zeit, um die jede angekündigte Anfrage die Grenze
// eines Kontos verlängert: der Mindestabstand (DefaultMinInterval) und
// reichlich Luft für die Antwort. Eine einzelne Anfrage darf länger dauern
// (DefaultRequestTimeout); erst der Durchschnitt aller zählt.
const RequestAllowance = 3 * time.Second

// ErrTimeLimit meldet, dass der Abruf eines Kontos seine Zeitgrenze erreicht hat.
var ErrTimeLimit = errors.New("account time limit reached")

// ErrWaitTooLong meldet, dass der Registrar eine längere Pause verlangt, als
// der Abruf warten kann.
var ErrWaitTooLong = errors.New("rate limit wait too long")

// timeLimit ist eine Zeitgrenze, die mit der angekündigten Arbeit wächst.
// context.WithTimeout kann das nicht: seine Frist steht von Anfang an fest.
type timeLimit struct {
	mu       sync.Mutex // schützt deadline und das Neustellen von timer
	deadline time.Time
	timer    *time.Timer
}

type timeLimitKey struct{}

// WithTimeLimit liefert einen Kontext, der nach base endet, mit ErrTimeLimit
// als Ursache (context.Cause). ExpectRequests schiebt das Ende hinaus. Der
// Aufrufer muss cancel aufrufen, wenn der Abruf fertig ist.
func WithTimeLimit(parent context.Context, base time.Duration) (ctx context.Context, cancel context.CancelFunc) {
	ctx, cancelCause := context.WithCancelCause(parent)
	l := &timeLimit{deadline: time.Now().Add(base)}
	l.timer = time.AfterFunc(base, func() { cancelCause(ErrTimeLimit) })
	return context.WithValue(ctx, timeLimitKey{}, l), func() {
		l.timer.Stop()
		cancelCause(context.Canceled)
	}
}

// ExpectRequests kündigt n weitere Anfragen an und verlängert die Zeitgrenze
// des Kontos um n mal RequestAllowance. Ein Adapter ruft es auf, sobald er
// weiß, wie viele Domains er einzeln abfragt. Ohne Grenze im Kontext oder
// nach ihrem Ablauf geschieht nichts.
func ExpectRequests(ctx context.Context, n int) {
	l, ok := ctx.Value(timeLimitKey{}).(*timeLimit)
	if !ok || n <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.timer.Stop() {
		return
	}
	l.deadline = l.deadline.Add(time.Duration(n) * RequestAllowance)
	l.timer.Reset(time.Until(l.deadline))
}

// CheckWait prüft vor einer Pause nach HTTP 429 oder 503, ob sie sich lohnt:
// wait darf höchstens longest sein und muss in die restliche Zeit des Kontos
// passen. Sonst kommt ErrWaitTooLong mit dem Grund zurück, statt dass der
// Abruf in seine Zeitgrenze hineinwartet.
func CheckWait(ctx context.Context, wait, longest time.Duration) error {
	if wait > longest {
		return fmt.Errorf("%w: the next try is due in %s, a sync waits at most %s", ErrWaitTooLong, wait.Round(time.Second), longest)
	}
	if left, ok := timeLeft(ctx); ok && wait >= left {
		return fmt.Errorf("%w: the next try is due in %s, only %s of the account's time limit is left", ErrWaitTooLong, wait.Round(time.Second), left.Round(time.Second))
	}
	return nil
}

// timeLeft ist die Zeit bis zum Ende von ctx; ok ist false ohne Grenze.
func timeLeft(ctx context.Context) (left time.Duration, ok bool) {
	deadline, ok := ctx.Deadline()
	if l, limited := ctx.Value(timeLimitKey{}).(*timeLimit); limited {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !ok || l.deadline.Before(deadline) {
			deadline, ok = l.deadline, true
		}
	}
	return time.Until(deadline), ok
}
