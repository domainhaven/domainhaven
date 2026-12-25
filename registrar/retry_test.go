package registrar_test

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/domainhaven/domainhaven/registrar"
)

func TestRetryWait(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	const base = registrar.BaseBackoff
	cases := []struct {
		header  string
		attempt int
		want    time.Duration
	}{
		{"30", 0, 30 * time.Second},
		{"0", 0, time.Second},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 0, 90 * time.Second},
		{"", 0, base},
		{"", 2, 4 * base},
		{"soon", 1, 2 * base},
		{"3600", 0, time.Hour},
		{"-5", 0, time.Second},
		{"99999999999", 0, math.MaxInt32 * time.Second},
	}
	for _, c := range cases {
		// Act
		got := registrar.RetryWait(c.header, now, c.attempt)

		// Assert
		if got != c.want {
			t.Errorf("RetryWait(%q, %d) = %v, want %v", c.header, c.attempt, got, c.want)
		}
	}
}

func TestRetry(t *testing.T) {
	t.Parallel()
	errLimited := errors.New("limited")
	cases := map[string]struct {
		waits   []time.Duration // je Versuch; null beendet
		slept   []time.Duration
		wantErr error
	}{
		"success without waiting": {[]time.Duration{0}, nil, nil},
		"success after waiting":   {[]time.Duration{time.Second, 2 * time.Second, 0}, []time.Duration{time.Second, 2 * time.Second}, nil},
		"gives up after the last retry": {
			[]time.Duration{time.Second, time.Second, time.Second, time.Second},
			[]time.Duration{time.Second, time.Second, time.Second}, errLimited,
		},
		"wait too long": {[]time.Duration{registrar.MaxRetryWait + time.Second}, nil, registrar.ErrWaitTooLong},
	}
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var slept []time.Duration
			sleep := func(_ context.Context, d time.Duration) error {
				slept = append(slept, d)
				return nil
			}
			try := func(attempt int) (time.Duration, error) {
				if tt.waits[attempt] == 0 {
					return 0, nil
				}
				return tt.waits[attempt], errLimited
			}

			// Act
			err := registrar.Retry(context.Background(), slog.New(slog.DiscardHandler), "/path", sleep, try)

			// Assert
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(slept, tt.slept) {
				t.Errorf("slept %v, want %v", slept, tt.slept)
			}
		})
	}
}

func TestSleepStopsWithTheContext(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	err := registrar.Sleep(ctx, time.Hour)

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if err := registrar.Sleep(context.Background(), time.Nanosecond); err != nil {
		t.Errorf("err = %v", err)
	}
}
