package refdata

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

// fakeTransport beantwortet jede Anfrage mit body oder err und zählt sie.
type fakeTransport struct {
	body  string
	err   error
	calls atomic.Int32
}

func (f *fakeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(f.body)), Header: http.Header{}}, nil
}

func parseUpper(data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("empty")
	}
	return strings.ToUpper(string(data)), nil
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newCache(t *testing.T, tr *fakeTransport, path string, c *clock) *Cache[string] {
	t.Helper()
	src := Source{Name: "test", URL: "https://ref.example/file", Path: path, MaxAge: 24 * time.Hour, MaxSize: 64}
	return New(src, parseUpper, &http.Client{Transport: tr}, nil, c.Now)
}

func TestGetFetchesOnceAndCachesUntilMaxAge(t *testing.T) {
	t.Parallel()
	// Arrange
	tr := &fakeTransport{body: "v1"}
	c := &clock{now: fixedNow}
	cache := newCache(t, tr, filepath.Join(t.TempDir(), "cache", "file"), c)

	// Act
	first, err1 := cache.Get(context.Background())
	c.now = fixedNow.Add(23 * time.Hour)
	second, err2 := cache.Get(context.Background())
	tr.body = "v2"
	c.now = fixedNow.Add(25 * time.Hour)
	third, err3 := cache.Get(context.Background())

	// Assert
	if err1 != nil || err2 != nil || err3 != nil {
		t.Fatal(err1, err2, err3)
	}
	if first != "V1" || second != "V1" || third != "V2" || tr.calls.Load() != 2 {
		t.Errorf("values = %q %q %q, calls = %d", first, second, third, tr.calls.Load())
	}
}

func TestGetWritesAndReusesTheDiskCopy(t *testing.T) {
	t.Parallel()
	// Arrange
	path := filepath.Join(t.TempDir(), "cache", "file")
	c := &clock{now: fixedNow}
	if _, err := newCache(t, &fakeTransport{body: "saved"}, path, c).Get(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fixedNow, fixedNow); err != nil {
		t.Fatal(err)
	}
	offline := &fakeTransport{err: errors.New("offline")}

	// Act
	got, err := newCache(t, offline, path, c).Get(context.Background())

	// Assert
	if err != nil || got != "SAVED" || offline.calls.Load() != 0 {
		t.Errorf("got %q, %v, calls = %d", got, err, offline.calls.Load())
	}
}

func TestGetKeepsTheStaleCopyWhenTheSourceFails(t *testing.T) {
	t.Parallel()
	// Arrange
	tr := &fakeTransport{body: "old"}
	c := &clock{now: fixedNow}
	cache := newCache(t, tr, "", c)
	if _, err := cache.Get(context.Background()); err != nil {
		t.Fatal(err)
	}
	tr.err = errors.New("offline")
	c.now = fixedNow.Add(48 * time.Hour)

	// Act
	got, err := cache.Get(context.Background())

	// Assert
	if err != nil || got != "OLD" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestGetFailsWithoutAnyCopyAndRetriesOnlyAfterAPause(t *testing.T) {
	t.Parallel()
	// Arrange
	tr := &fakeTransport{err: errors.New("offline")}
	c := &clock{now: fixedNow}
	cache := newCache(t, tr, "", c)

	// Act
	_, err1 := cache.Get(context.Background())
	_, err2 := cache.Get(context.Background())
	c.now = fixedNow.Add(RetryInterval)
	_, err3 := cache.Get(context.Background())

	// Assert
	if !errors.Is(err1, ErrUnavailable) || !errors.Is(err2, ErrUnavailable) || !errors.Is(err3, ErrUnavailable) {
		t.Errorf("errors = %v, %v, %v", err1, err2, err3)
	}
	if tr.calls.Load() != 2 {
		t.Errorf("calls = %d, want 2", tr.calls.Load())
	}
}

func TestGetRejectsOversizedAndInvalidResponses(t *testing.T) {
	t.Parallel()
	for desc, body := range map[string]string{"too large": strings.Repeat("x", 65), "invalid": ""} {
		t.Run(desc, func(t *testing.T) {
			// Arrange
			cache := newCache(t, &fakeTransport{body: body}, "", &clock{now: fixedNow})

			// Act
			_, err := cache.Get(context.Background())

			// Assert
			if !errors.Is(err, ErrUnavailable) {
				t.Errorf("err = %v", err)
			}
		})
	}
}
