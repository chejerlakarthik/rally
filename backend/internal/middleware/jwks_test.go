package middleware

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These tests cover the fetch and refresh of the identity provider's signing
// keys. They never call Auth0: a local server stands in for the provider, and a
// transport sends the request the cache builds for the test domain to it.

// fakeClock is the cache's clock, so a test can expire the cache without sleeping.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeProvider is a stand-in identity provider and the key cache wired to it.
type fakeProvider struct {
	cache *jwksCache
	clock *fakeClock

	hits atomic.Int32
	stop chan struct{}

	mu      sync.Mutex
	handler http.HandlerFunc
}

// newFakeProvider starts the provider, builds an empty key cache that fetches
// from it, and installs that cache for the duration of the test.
func newFakeProvider(t *testing.T, handler http.HandlerFunc) *fakeProvider {
	t.Helper()

	p := &fakeProvider{
		clock:   &fakeClock{t: time.Now()},
		stop:    make(chan struct{}),
		handler: handler,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		p.mu.Lock()
		h := p.handler
		p.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	// Registered after srv.Close, so it runs first and lets a hung handler return.
	t.Cleanup(func() {
		close(p.stop)
		p.settle()
	})

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("failed to parse the test server URL: %v", err)
	}
	wantURL := "https://" + testDomain + "/.well-known/jwks.json"

	p.cache = newJWKSCache()
	p.cache.now = p.clock.Now
	p.cache.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != wantURL {
			return nil, fmt.Errorf("unexpected JWKS URL %s", r.URL)
		}
		out := r.Clone(r.Context())
		out.URL.Scheme, out.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(out)
	})}
	swapKeyCache(t, p.cache)

	return p
}

func (p *fakeProvider) serve(handler http.HandlerFunc) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.handler = handler
}

func (p *fakeProvider) fetches() int { return int(p.hits.Load()) }

// settle returns when the cache has no fetch in flight. The cache refreshes on
// its own goroutine, so a test calls this before it counts fetches or ends.
func (p *fakeProvider) settle() {
	for {
		p.cache.mu.Lock()
		call := p.cache.inflight
		p.cache.mu.Unlock()
		if call == nil {
			return
		}
		<-call.done
	}
}

// gate makes the provider hold every answer until the returned release
// function is called. entered receives one value for each request that arrives.
func (p *fakeProvider) gate(answer http.HandlerFunc) (entered <-chan struct{}, release func()) {
	arrivals := make(chan struct{}, 64)
	open := make(chan struct{})
	p.serve(func(w http.ResponseWriter, r *http.Request) {
		arrivals <- struct{}{}
		select {
		case <-open:
		case <-p.stop:
		}
		answer(w, r)
	})
	var once sync.Once
	return arrivals, func() { once.Do(func() { close(open) }) }
}

// expectWaiters returns a WaitGroup that is done when n requests wait for a
// fetch, so a test can release the provider only when they all overlap it.
func (p *fakeProvider) expectWaiters(n int) *sync.WaitGroup {
	var waiting sync.WaitGroup
	waiting.Add(n)
	seen := 0
	p.cache.onWait = func() {
		if seen++; seen <= n {
			waiting.Done()
		}
	}
	return &waiting
}

// publish answers with the key set that holds all the given keys.
func publish(keys ...*signingKey) http.HandlerFunc {
	var set JWKS
	for _, k := range keys {
		set.Keys = append(set.Keys, k.jwks.Keys...)
	}
	body, _ := json.Marshal(set)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

// hang never answers. It returns when the client gives up or the test ends.
func (p *fakeProvider) hang() http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-p.stop:
		}
	}
}

// validateAll runs n simultaneous validations of token and returns their errors.
func validateAll(n int, token string) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = ValidateToken(testConfig(), token)
		}(i)
	}
	wg.Wait()
	return errs
}

// validateWithin fails the test if one validation takes longer than limit.
func validateWithin(t *testing.T, limit time.Duration, token string) error {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		_, err := ValidateToken(testConfig(), token)
		done <- err
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("validation did not return within %v: the JWKS fetch is not bounded", limit)
		return nil
	}
}

func requireAllValid(t *testing.T, errs []error) {
	t.Helper()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("request %d: expected the token to verify, got %v", i, err)
		}
	}
}

func requireFetches(t *testing.T, p *fakeProvider, want int) {
	t.Helper()
	p.settle()
	if got := p.fetches(); got != want {
		t.Fatalf("expected %d JWKS fetches, got %d", want, got)
	}
}

func TestNewJWKSCache_BoundsTheFetch(t *testing.T) {
	c := newJWKSCache()
	if c.fetchTimeout <= 0 || c.fetchTimeout > 10*time.Second {
		t.Fatalf("expected a fetch timeout of a few seconds, got %v", c.fetchTimeout)
	}
}

func TestKeyCache_ConcurrentColdRequestsFetchOnce(t *testing.T) {
	const n = 32
	key := newSigningKey(t, testKeyID)
	p := newFakeProvider(t, nil)

	// The provider holds its answer until all n requests wait for the one
	// fetch, so every request overlaps it.
	_, release := p.gate(publish(key))
	waiting := p.expectWaiters(n)

	token := key.sign(t, testKeyID, nil)
	errs := make([]error, n)
	var finished sync.WaitGroup
	for i := 0; i < n; i++ {
		finished.Add(1)
		go func(i int) {
			defer finished.Done()
			_, errs[i] = ValidateToken(testConfig(), token)
		}(i)
	}
	waiting.Wait()
	if got := p.fetches(); got > 1 {
		t.Fatalf("expected one fetch in flight for %d waiting requests, got %d", n, got)
	}
	release()
	finished.Wait()

	requireAllValid(t, errs)
	requireFetches(t, p, 1)
}

// inTime fails the test if fn does not return. It guards against a hang: the
// tests that use it prove promptness by the provider's gate, which stays shut
// while fn runs, and not by the clock.
func inTime(t *testing.T, what string, fn func()) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return while the provider was hanging", what)
	}
}

func TestKeyCache_ExpiredCacheDoesNotBlockKnownKeysOnAHangingProvider(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	p := newFakeProvider(t, publish(key))
	token := key.sign(t, testKeyID, nil)

	requireAllValid(t, validateAll(1, token))
	requireFetches(t, p, 1)

	// The cache expires and the provider stops answering. The gate stays shut
	// until the end of the test, so a request that returns did not wait for it.
	entered, release := p.gate(publish(key))
	defer release()
	p.clock.Advance(jwksTTL + time.Minute)

	inTime(t, "32 requests with a cached key", func() {
		requireAllValid(t, validateAll(32, token))
	})

	// Exactly one refresh is in flight, and more requests do not start another.
	<-entered
	inTime(t, "32 more requests with a cached key", func() {
		requireAllValid(t, validateAll(32, token))
	})
	if got := p.fetches(); got != 2 {
		t.Fatalf("expected one refresh in flight (2 fetches in total), got %d", got)
	}

	// A junk token cannot make the valid requests wait either: it waits for the
	// refresh alone.
	junk := newSigningKey(t, "attacker").sign(t, "no-such-kid", nil)
	waiting := p.expectWaiters(1)
	junkDone := make(chan error, 1)
	go func() {
		_, err := ValidateToken(testConfig(), junk)
		junkDone <- err
	}()
	waiting.Wait()
	inTime(t, "a request with a cached key behind a waiting junk token", func() {
		requireAllValid(t, validateAll(8, token))
	})

	release()
	if err := <-junkDone; err == nil || errors.Is(err, errJWKSUnavailable) {
		t.Fatalf("expected the junk token to be rejected as a bad token, got %v", err)
	}
	requireFetches(t, p, 2)

	// The refresh completed: the cache is fresh again.
	requireAllValid(t, validateAll(8, token))
	requireFetches(t, p, 2)
}

func TestKeyCache_RotationDuringExpiredCacheWaitsForTheRefresh(t *testing.T) {
	oldKey := newSigningKey(t, "key-2025")
	newKey := newSigningKey(t, "key-2026")
	p := newFakeProvider(t, publish(oldKey))

	requireAllValid(t, validateAll(1, oldKey.sign(t, "key-2025", nil)))

	_, release := p.gate(publish(oldKey, newKey))
	defer release()
	p.clock.Advance(jwksTTL + time.Minute)

	// Tokens from the new key are not in the cached set, so they wait for the
	// refresh. Tokens from the old key are answered at once.
	const n = 16
	waiting := p.expectWaiters(n)
	rotated := newKey.sign(t, "key-2026", nil)
	errs := make([]error, n)
	var finished sync.WaitGroup
	for i := 0; i < n; i++ {
		finished.Add(1)
		go func(i int) {
			defer finished.Done()
			_, errs[i] = ValidateToken(testConfig(), rotated)
		}(i)
	}
	waiting.Wait()
	inTime(t, "requests with the old key", func() {
		requireAllValid(t, validateAll(8, oldKey.sign(t, "key-2025", nil)))
	})

	release()
	finished.Wait()
	requireAllValid(t, errs)
	requireFetches(t, p, 2)
}

func TestKeyCache_ConcurrentRefreshAfterExpiryFetchesOnce(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	p := newFakeProvider(t, publish(key))
	token := key.sign(t, testKeyID, nil)

	requireAllValid(t, validateAll(1, token))
	requireFetches(t, p, 1)

	// Still fresh just before the lifetime ends: no fetch.
	p.clock.Advance(jwksTTL - time.Second)
	requireAllValid(t, validateAll(32, token))
	requireFetches(t, p, 1)

	p.clock.Advance(2 * time.Second)
	requireAllValid(t, validateAll(32, token))
	requireFetches(t, p, 2)
}

func TestKeyCache_KeyRotationRefreshesOnceThenVerifies(t *testing.T) {
	oldKey := newSigningKey(t, "key-2025")
	newKey := newSigningKey(t, "key-2026")
	p := newFakeProvider(t, publish(oldKey))

	requireAllValid(t, validateAll(1, oldKey.sign(t, "key-2025", nil)))
	requireFetches(t, p, 1)

	// The provider rotates while the cache is still fresh. The first refresh
	// that an unknown key ID may trigger is allowed after the minimum interval.
	p.serve(publish(oldKey, newKey))
	p.clock.Advance(jwksUnknownKidInterval)

	requireAllValid(t, validateAll(32, newKey.sign(t, "key-2026", nil)))
	requireFetches(t, p, 2)

	// Both keys are now cached: no more fetches for either.
	requireAllValid(t, validateAll(4, newKey.sign(t, "key-2026", nil)))
	requireAllValid(t, validateAll(4, oldKey.sign(t, "key-2025", nil)))
	requireFetches(t, p, 2)
}

func TestKeyCache_UnknownKidFloodIsRateLimited(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	attacker := newSigningKey(t, "attacker")
	p := newFakeProvider(t, publish(key))

	requireAllValid(t, validateAll(1, key.sign(t, testKeyID, nil)))
	requireFetches(t, p, 1)

	flood := func(round string) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, 64)
		for i := range errs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				kid := fmt.Sprintf("random-%s-%d", round, i)
				_, errs[i] = ValidateToken(testConfig(), attacker.sign(t, kid, nil))
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err == nil {
				t.Fatalf("round %s: token %d with an unknown key ID was accepted", round, i)
			}
			// A bad token, not a provider outage: the caller must get a 401.
			if errors.Is(err, errJWKSUnavailable) {
				t.Fatalf("round %s: token %d was reported as a provider failure", round, i)
			}
		}
	}

	// Inside the interval that follows the last fetch: no fetch at all.
	flood("a")
	p.clock.Advance(jwksUnknownKidInterval - time.Second)
	flood("b")
	requireFetches(t, p, 1)

	// One refresh per interval, however many tokens arrive.
	p.clock.Advance(time.Second)
	flood("c")
	flood("d")
	requireFetches(t, p, 2)

	p.clock.Advance(jwksUnknownKidInterval)
	flood("e")
	requireFetches(t, p, 3)

	// The real key still verifies throughout.
	requireAllValid(t, validateAll(1, key.sign(t, testKeyID, nil)))
	requireFetches(t, p, 3)
}

func TestKeyCache_ProviderTimeoutFailsClosedWithNoCache(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	p := newFakeProvider(t, nil)
	p.serve(p.hang())
	p.cache.fetchTimeout = 100 * time.Millisecond

	err := validateWithin(t, 3*time.Second, key.sign(t, testKeyID, nil))
	if !errors.Is(err, errJWKSUnavailable) {
		t.Fatalf("expected the provider failure error, got %v", err)
	}

	// The handler reports the outage as a server error, as it did before.
	p.clock.Advance(jwksFailureBackoff)
	r, _ := routerWith(RequireValidToken(testConfig()))
	if w := do(r, "Bearer "+key.sign(t, testKeyID, nil)); w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when no keys can be fetched, got %d", w.Code)
	}
}

func TestKeyCache_ProviderTimeoutServesStaleKeysWithinBound(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	p := newFakeProvider(t, publish(key))
	p.cache.fetchTimeout = 100 * time.Millisecond
	token := key.sign(t, testKeyID, nil)

	requireAllValid(t, validateAll(1, token))

	p.serve(p.hang())
	p.clock.Advance(jwksTTL + time.Minute)

	if err := validateWithin(t, 3*time.Second, token); err != nil {
		t.Fatalf("expected the stale keys to verify the token, got %v", err)
	}
	requireFetches(t, p, 2)

	// Past the stale bound the old keys are no longer trusted.
	p.clock.Advance(jwksMaxStale)
	if err := validateWithin(t, 3*time.Second, token); !errors.Is(err, errJWKSUnavailable) {
		t.Fatalf("expected the provider failure error past the stale bound, got %v", err)
	}
}

func TestKeyCache_ProviderFailure(t *testing.T) {
	key := newSigningKey(t, testKeyID)

	validBody, _ := json.Marshal(key.jwks)
	oversized := `{"padding":"` + strings.Repeat("a", jwksMaxBodyBytes) + `",` + string(validBody[1:])

	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "status 500",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "boom", http.StatusInternalServerError)
			},
		},
		{
			name: "status 500 with a valid key set in the body",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write(validBody)
			},
		},
		{
			name: "malformed JSON",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"keys":[{"kid":`))
			},
		},
		{
			name: "not JSON",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("<html>maintenance</html>"))
			},
		},
		{
			name: "empty key set",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"keys":[]}`))
			},
		},
		{
			name: "body larger than the limit",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(oversized))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/no cache fails closed", func(t *testing.T) {
			p := newFakeProvider(t, tc.handler)

			err := validateWithin(t, 3*time.Second, key.sign(t, testKeyID, nil))
			if !errors.Is(err, errJWKSUnavailable) {
				t.Fatalf("expected the provider failure error, got %v", err)
			}
			requireFetches(t, p, 1)
		})

		t.Run(tc.name+"/stale keys within the bound", func(t *testing.T) {
			p := newFakeProvider(t, publish(key))
			token := key.sign(t, testKeyID, nil)
			requireAllValid(t, validateAll(1, token))

			p.serve(tc.handler)
			p.clock.Advance(jwksTTL + time.Minute)
			requireAllValid(t, validateAll(8, token))
			requireFetches(t, p, 2)

			// Just inside the bound, measured from the last successful fetch.
			p.clock.Advance(jwksMaxStale - jwksTTL - 2*time.Minute)
			requireAllValid(t, validateAll(1, token))

			p.clock.Advance(2 * time.Minute)
			if err := validateWithin(t, 3*time.Second, token); !errors.Is(err, errJWKSUnavailable) {
				t.Fatalf("expected the provider failure error past the stale bound, got %v", err)
			}
		})
	}
}

func TestKeyCache_FailedRefreshIsNotRetriedWithinBackoff(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	p := newFakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	token := key.sign(t, testKeyID, nil)

	// With no keys, requests inside the backoff fail at once, without a fetch.
	for i := 0; i < 5; i++ {
		if err := validateWithin(t, 3*time.Second, token); !errors.Is(err, errJWKSUnavailable) {
			t.Fatalf("expected the provider failure error, got %v", err)
		}
	}
	requireFetches(t, p, 1)

	// The provider recovers: the next attempt after the backoff succeeds.
	p.serve(publish(key))
	p.clock.Advance(jwksFailureBackoff)
	requireAllValid(t, validateAll(8, token))
	requireFetches(t, p, 2)

	// An expired cache and a failing provider: one attempt per backoff period,
	// and the stale keys answer the rest.
	p.serve(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	p.clock.Advance(jwksTTL + time.Minute)
	requireAllValid(t, validateAll(8, token))
	requireAllValid(t, validateAll(8, token))
	requireFetches(t, p, 3)

	p.clock.Advance(jwksFailureBackoff)
	requireAllValid(t, validateAll(8, token))
	requireFetches(t, p, 4)
}

func TestKeyCache_UnconfiguredDomainDoesNotFetch(t *testing.T) {
	p := newFakeProvider(t, publish(newSigningKey(t, testKeyID)))

	if _, err := p.cache.keySet("", testKeyID); err == nil {
		t.Fatal("expected an error when AUTH0_DOMAIN is not configured")
	}
	requireFetches(t, p, 0)
}

// Requests that hit the fresh cache must not race with a refresh that replaces
// the key set. The race detector is the assertion here.
func TestKeyCache_FreshHitsDuringRefreshesDoNotRace(t *testing.T) {
	key := newSigningKey(t, testKeyID)
	attacker := newSigningKey(t, "attacker")
	p := newFakeProvider(t, publish(key))
	token := key.sign(t, testKeyID, nil)

	requireAllValid(t, validateAll(1, token))

	for round := 0; round < 20; round++ {
		// Odd rounds allow an unknown-kid refresh, even rounds expire the cache.
		if round%2 == 1 {
			p.clock.Advance(jwksUnknownKidInterval)
		} else {
			p.clock.Advance(jwksTTL)
		}
		unknown := attacker.sign(t, fmt.Sprintf("unknown-%d", round), nil)

		var wg sync.WaitGroup
		known := make([]error, 24)
		for i := range known {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, known[i] = ValidateToken(testConfig(), token)
			}(i)
			if i%6 == 0 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := ValidateToken(testConfig(), unknown); err == nil {
						t.Error("a token with an unknown key ID was accepted")
					}
				}()
			}
		}
		wg.Wait()
		requireAllValid(t, known)
	}
}

func TestKeyCache_UnknownKidRefreshRetriesAfterFailureBackoff(t *testing.T) {
	oldKey := newSigningKey(t, "key-2025")
	newKey := newSigningKey(t, "key-2026")
	p := newFakeProvider(t, publish(oldKey))
	rotated := newKey.sign(t, "key-2026", nil)

	requireAllValid(t, validateAll(1, oldKey.sign(t, "key-2025", nil)))
	requireFetches(t, p, 1)

	// The provider rotates, but the refresh that the new key ID triggers fails.
	p.serve(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	p.clock.Advance(jwksUnknownKidInterval)
	if _, err := ValidateToken(testConfig(), rotated); err == nil {
		t.Fatal("expected the token to be rejected while its key is not fetched")
	}
	requireFetches(t, p, 2)

	// Inside the failure backoff there is no retry.
	p.serve(publish(oldKey, newKey))
	p.clock.Advance(jwksFailureBackoff - time.Second)
	if _, err := ValidateToken(testConfig(), rotated); err == nil {
		t.Fatal("expected the token to be rejected inside the failure backoff")
	}
	requireFetches(t, p, 2)

	// After it, the retry does not wait for the longer unknown-kid interval.
	p.clock.Advance(time.Second)
	requireAllValid(t, validateAll(8, rotated))
	requireFetches(t, p, 3)
}
