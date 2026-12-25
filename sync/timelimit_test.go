package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/domainhaven/domainhaven/model"
	"github.com/domainhaven/domainhaven/registrar"
	"github.com/domainhaven/domainhaven/registrar/ionos"
	"github.com/domainhaven/domainhaven/registrar/ovhcloud"
	"github.com/domainhaven/domainhaven/secret"
	"github.com/domainhaven/domainhaven/store"
)

// fakeRegistrar spielt die APIs von IONOS und OVHcloud für size Domains. Er
// antwortet im Speicher statt über einen Port: nur so läuft die künstliche
// Uhr von synctest, die beim Warten auf das Netz stehen bliebe.
type fakeRegistrar struct {
	size int
	// latency ist die Zeit bis zu jeder Antwort
	latency time.Duration
	// silentAfter ist die Zahl der Anfragen, nach der keine Antwort mehr
	// kommt; null heißt nie
	silentAfter int
	// limited nennt je Nummer einer Anfrage das Retry-After, mit dem sie
	// HTTP 429 bekommt
	limited map[int]string

	requests int
}

func (f *fakeRegistrar) RoundTrip(req *http.Request) (*http.Response, error) {
	f.requests++
	if f.silentAfter > 0 && f.requests > f.silentAfter {
		<-req.Context().Done()
		return nil, context.Cause(req.Context())
	}
	select {
	case <-time.After(f.latency):
	case <-req.Context().Done():
		return nil, context.Cause(req.Context())
	}
	rec := httptest.NewRecorder()
	if retryAfter, ok := f.limited[f.requests]; ok {
		rec.Header().Set("Retry-After", retryAfter)
		rec.WriteHeader(http.StatusTooManyRequests)
		return rec.Result(), nil
	}
	_ = json.NewEncoder(rec).Encode(f.answer(req))
	return rec.Result(), nil
}

func (f *fakeRegistrar) answer(req *http.Request) any {
	switch path := req.URL.Path; path {
	case "/domains/v1/domainitems":
		offset, _ := strconv.Atoi(req.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(req.URL.Query().Get("limit"))
		items := []map[string]string{}
		for i := offset; i < min(offset+limit, f.size); i++ {
			items = append(items, map[string]string{"id": fmt.Sprintf("00000000-0000-4000-8000-%012d", i), "name": fakeName(i)})
		}
		return map[string]any{"count": f.size, "domains": items}
	case "/1.0/auth/time":
		// Die Uhr der Bubble beginnt im Jahr 2000, das der Adapter ablehnt
		return fixedNow.Unix()
	case "/1.0/domain":
		names := make([]string, f.size)
		for i := range names {
			names[i] = fakeName(i)
		}
		return names
	default:
		// Details; beide APIs nennen das Ablaufdatum expirationDate
		return map[string]string{"expirationDate": "2027-08-13T04:00:00Z"}
	}
}

func fakeName(i int) string { return fmt.Sprintf("domain-%04d.test", i) }

// fixedSecret liefert für jede Referenz denselben erfundenen Wert.
type fixedSecret string

func (s fixedSecret) Lookup(context.Context, string) (secret.Value, error) {
	return secret.NewValue(string(s)), nil
}

// limitedAdapters sind die Adapter, die jede Domain einzeln abfragen.
var limitedAdapters = map[string]struct {
	register func(*registrar.Registry) error
	secrets  secret.Backend
	account  model.RegistrarAccount
}{
	"ionos": {ionos.Register, fixedSecret("fixtureprefix.fixture"), model.RegistrarAccount{ID: "big", Adapter: ionos.AdapterName,
		Secrets: map[string]string{ionos.SecretAPIKey: "KEY"}}},
	"ovhcloud": {ovhcloud.Register, fixedSecret("fixture"), model.RegistrarAccount{ID: "big", Adapter: ovhcloud.AdapterName,
		Secrets: map[string]string{ovhcloud.SecretApplicationKey: "KEY", ovhcloud.SecretApplicationSecret: "SECRET", ovhcloud.SecretConsumerKey: "CONSUMER"}}},
}

// forEachLimitedAdapter führt test je Adapter in einer eigenen Bubble mit
// den Zeitgrenzen und dem Anfrageabstand der Produktion aus.
func forEachLimitedAdapter(t *testing.T, test func(t *testing.T, fake *fakeRegistrar, sync func() (model.AccountStatus, time.Duration))) {
	t.Helper()
	for name, a := range limitedAdapters {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := &fakeRegistrar{}
				registry := registrar.NewRegistry()
				if err := a.register(registry); err != nil {
					t.Fatal(err)
				}
				s := &Syncer{
					Accounts: registrar.StaticAccounts([]model.RegistrarAccount{a.account}),
					Registry: registry,
					Repo:     &Repo{Store: store.NewJSONFile(t.TempDir())},
					Deps: registrar.Deps{
						Secrets: a.secrets,
						HTTP:    registrar.NewHTTPWith(fake, registrar.DefaultRequestTimeout, registrar.DefaultMinInterval),
					},
				}
				test(t, fake, func() (model.AccountStatus, time.Duration) {
					t.Helper()
					start := time.Now()
					res, err := s.Run(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					return res.Accounts[0], time.Since(start)
				})
			})
		})
	}
}

func TestAccountOf1000DomainsSyncs(t *testing.T) {
	t.Parallel()
	forEachLimitedAdapter(t, func(t *testing.T, fake *fakeRegistrar, sync func() (model.AccountStatus, time.Duration)) {
		// Arrange: langsamer als der Mindestabstand, und einmal gedrosselt
		fake.size = 1000
		fake.latency = 1500 * time.Millisecond
		fake.limited = map[int]string{700: "300"}

		// Act
		st, took := sync()

		// Assert
		if st.Error != "" || st.Domains != 1000 {
			t.Fatalf("status = %+v after %s, want 1000 domains", st, took)
		}
	})
}

func TestRequestsKeepTheirMinimumInterval(t *testing.T) {
	t.Parallel()
	forEachLimitedAdapter(t, func(t *testing.T, fake *fakeRegistrar, sync func() (model.AccountStatus, time.Duration)) {
		// Arrange
		fake.size = 1000

		// Act
		st, took := sync()

		// Assert
		if st.Error != "" {
			t.Fatalf("error = %q", st.Error)
		}
		if want := time.Duration(fake.requests-1) * registrar.DefaultMinInterval; took < want {
			t.Errorf("%d requests took %s, want at least %s", fake.requests, took, want)
		}
	})
}

func TestSilentRegistrarEndsAfterOneRequestTimeout(t *testing.T) {
	t.Parallel()
	forEachLimitedAdapter(t, func(t *testing.T, fake *fakeRegistrar, sync func() (model.AccountStatus, time.Duration)) {
		// Arrange: die Listen und die ersten Details kommen noch an
		fake.size = 1000
		fake.silentAfter = 100

		// Act
		st, took := sync()

		// Assert
		if st.Error == "" || fake.requests != 101 {
			t.Fatalf("error = %q after %d requests, want an error at request 101", st.Error, fake.requests)
		}
		if limit := 100*registrar.DefaultMinInterval + registrar.DefaultRequestTimeout; took > limit {
			t.Errorf("ended after %s, want at most %s", took, limit)
		}
	})
}

func TestSlowRegistrarEndsAtTheAccountTimeLimit(t *testing.T) {
	t.Parallel()
	forEachLimitedAdapter(t, func(t *testing.T, fake *fakeRegistrar, sync func() (model.AccountStatus, time.Duration)) {
		// Arrange: jede Antwort bleibt knapp unter der Grenze einer Anfrage
		fake.size = 1000
		fake.latency = 25 * time.Second

		// Act
		st, took := sync()

		// Assert
		if !strings.Contains(st.Error, registrar.ErrTimeLimit.Error()) {
			t.Errorf("error = %q, want it to name the time limit", st.Error)
		}
		if want := DefaultAccountTimeout + 1000*registrar.RequestAllowance; took != want {
			t.Errorf("ended after %s, want %s", took, want)
		}
	})
}

func TestRetryAfterThatCannotBeHonouredFailsAtOnce(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		limited map[int]string
		want    string
	}{
		"longer than the longest wait": {map[int]string{5: "3600"}, "the next try is due in 1h0m0s, a sync waits at most 5m0s"},
		// Die zweite Pause passt nicht mehr in die restliche Minute
		"longer than the time left": {map[int]string{1: "300", 2: "300"}, "the next try is due in 5m0s, only 1m0s of the account's time limit is left"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			forEachLimitedAdapter(t, func(t *testing.T, fake *fakeRegistrar, sync func() (model.AccountStatus, time.Duration)) {
				// Arrange
				fake.size = 10
				fake.limited = tc.limited

				// Act
				st, _ := sync()

				// Assert
				if !strings.Contains(st.Error, "HTTP 429") || !strings.Contains(st.Error, tc.want) {
					t.Errorf("error = %q, want HTTP 429 and %q", st.Error, tc.want)
				}
				if _, last := tc.limited[fake.requests]; !last {
					t.Errorf("%d requests, want none after the refused wait", fake.requests)
				}
			})
		})
	}
}

func TestFetchKeepsTheErrorOfAnAdapterThatIgnoresTheCause(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		registry := registrar.NewRegistry()
		err := registry.Register("fake", func(context.Context, model.RegistrarAccount, registrar.Deps) (registrar.Reader, error) {
			return waitingReader{}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		s := &Syncer{Registry: registry, AccountTimeout: time.Minute}

		// Act
		_, err = s.fetch(t.Context(), model.RegistrarAccount{ID: "a", Adapter: "fake"})

		// Assert
		if !errors.Is(err, registrar.ErrTimeLimit) || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want ErrTimeLimit and the adapter's error", err)
		}
	})
}

// waitingReader wartet, bis der Kontext endet, und meldet nur ctx.Err().
type waitingReader struct{}

func (waitingReader) ListDomains(ctx context.Context) ([]model.Domain, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
