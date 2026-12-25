package registrar

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTimeLimitEndsTheContextWithItsCause(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		start := time.Now()
		ctx, cancel := WithTimeLimit(t.Context(), time.Minute)
		defer cancel()

		// Act
		<-ctx.Done()

		// Assert
		if got := time.Since(start); got != time.Minute {
			t.Errorf("ended after %s, want 1m", got)
		}
		if cause := context.Cause(ctx); !errors.Is(cause, ErrTimeLimit) {
			t.Errorf("cause = %v, want ErrTimeLimit", cause)
		}
	})
}

func TestExpectRequestsExtendsTheTimeLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		start := time.Now()
		ctx, cancel := WithTimeLimit(t.Context(), time.Minute)
		defer cancel()
		// Virtuelle Zeit von synctest, kein echtes Warten
		time.Sleep(30 * time.Second)

		// Act
		ExpectRequests(ctx, 100)
		ExpectRequests(ctx, 0)
		ExpectRequests(ctx, -5)
		<-ctx.Done()

		// Assert: gezählt wird ab dem Beginn, nicht ab der Ankündigung
		if got, want := time.Since(start), time.Minute+100*RequestAllowance; got != want {
			t.Errorf("ended after %s, want %s", got, want)
		}
	})
}

func TestExpectRequestsDoesNotReviveAnExpiredLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		ctx, cancel := WithTimeLimit(t.Context(), time.Minute)
		defer cancel()
		<-ctx.Done()

		// Act
		ExpectRequests(ctx, 100)

		// Assert
		if left, ok := timeLeft(ctx); !ok || left > 0 {
			t.Errorf("time left = %s, %t, want none", left, ok)
		}
	})
}

func TestCancelIsNotReportedAsTimeLimit(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := WithTimeLimit(t.Context(), time.Hour)

	// Act
	cancel()

	// Assert
	if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) || errors.Is(cause, ErrTimeLimit) {
		t.Errorf("cause = %v, want context.Canceled", cause)
	}
}

func TestExpectRequestsWithoutALimitDoesNothing(t *testing.T) {
	t.Parallel()
	// Act
	ExpectRequests(t.Context(), 10)

	// Assert
	if left, ok := timeLeft(t.Context()); ok {
		t.Errorf("time left = %s, want no limit", left)
	}
}

func TestCheckWait(t *testing.T) {
	t.Parallel()
	limited := func(ctx context.Context) (context.Context, context.CancelFunc) {
		return WithTimeLimit(ctx, time.Minute)
	}
	// Eine frühere Frist des Aufrufers zählt auch
	outerDeadline := func(ctx context.Context) (context.Context, context.CancelFunc) {
		outer, cancelOuter := context.WithTimeout(ctx, 10*time.Second)
		inner, cancel := WithTimeLimit(outer, time.Minute)
		return inner, func() { cancel(); cancelOuter() }
	}
	cases := map[string]struct {
		limit func(context.Context) (context.Context, context.CancelFunc)
		wait  time.Duration
		want  string // leer: die Pause ist erlaubt
	}{
		"fits":                    {limited, 59 * time.Second, ""},
		"no limit":                {context.WithCancel, 5 * time.Minute, ""},
		"longer than the longest": {context.WithCancel, 2 * time.Hour, "the next try is due in 2h0m0s, a sync waits at most 5m0s"},
		"longer than what is left": {limited, 2 * time.Minute,
			"the next try is due in 2m0s, only 1m0s of the account's time limit is left"},
		"exactly what is left":     {limited, time.Minute, "only 1m0s"},
		"longer than the caller's": {outerDeadline, 30 * time.Second, "only 10s"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Arrange
				ctx, cancel := tc.limit(t.Context())
				defer cancel()

				// Act
				err := CheckWait(ctx, tc.wait, 5*time.Minute)

				// Assert
				if tc.want == "" {
					if err != nil {
						t.Fatalf("CheckWait(%s) = %v, want nil", tc.wait, err)
					}
					return
				}
				if !errors.Is(err, ErrWaitTooLong) || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("CheckWait(%s) = %v, want %q", tc.wait, err, tc.want)
				}
			})
		})
	}
}
