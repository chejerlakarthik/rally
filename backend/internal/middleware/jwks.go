package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"
)

type JWKS struct {
	Keys []JSONWebKey `json:"keys"`
}

type JSONWebKey struct {
	Kty string   `json:"kty"`
	Kid string   `json:"kid"`
	Use string   `json:"use"`
	N   string   `json:"n"`
	E   string   `json:"e"`
	X5c []string `json:"x5c"`
}

const (
	// jwksTTL is how long a fetched key set is used before a refresh is due.
	jwksTTL = time.Hour

	// jwksMaxStale is how long after its fetch a key set may still verify
	// tokens when every later refresh has failed. An identity provider outage
	// then does not sign every member out, but a key the provider has withdrawn
	// stops being trusted after this bound even if the provider stays
	// unreachable.
	jwksMaxStale = 6 * time.Hour

	// jwksUnknownKidInterval is the minimum time between a fetch and a refresh
	// that a token with an unknown key ID triggers. It lets a key rotation take
	// effect within a minute, and it stops a flood of tokens with invented key
	// IDs from becoming a flood of requests to the provider.
	jwksUnknownKidInterval = time.Minute

	// jwksFailureBackoff is the minimum time between a failed fetch and the next
	// attempt. Inside it, requests get the stale keys or the error at once
	// instead of each waiting for a fetch that will probably fail again.
	jwksFailureBackoff = 10 * time.Second

	// jwksFetchTimeout bounds one fetch, from the connection to the last byte
	// of the body.
	jwksFetchTimeout = 5 * time.Second

	// jwksMaxBodyBytes bounds the response body. A real key set is a few
	// kilobytes.
	jwksMaxBodyBytes = 1 << 20
)

// jwksCache holds the identity provider's signing keys for the process. It is
// safe for concurrent use: the mutex guards every field below it, and a field
// is only read into a local variable while the mutex is held. At most one fetch
// runs at a time, on its own goroutine, which always ends within fetchTimeout.
//
// A request waits for a fetch only when the cache cannot answer it: there is no
// usable key set, or the set does not hold the token's key ID. A request whose
// key is in a usable set gets that set at once, even when a refresh is due or
// in flight, so a slow provider does not slow down valid requests.
//
// The cache holds one key set, for the one Auth0 tenant the server is
// configured with.
type jwksCache struct {
	mu        sync.Mutex
	keys      *JWKS     // last key set fetched successfully, nil until then
	fetchedAt time.Time // when keys was fetched
	failedAt  time.Time // when the last fetch failed
	lastErr   error     // why it failed, nil if the last fetch succeeded
	inflight  *jwksFetch

	// Seams for tests. They are set before first use and not changed after.
	now          func() time.Time
	client       *http.Client
	fetchTimeout time.Duration
	onWait       func() // called, with mu held, when a request starts to wait for a fetch
}

// jwksFetch is one fetch in flight. done is closed when it ends, and keys and
// err are final from then on.
type jwksFetch struct {
	done chan struct{}
	keys *JWKS
	err  error
}

func newJWKSCache() *jwksCache {
	return &jwksCache{
		now:          time.Now,
		client:       &http.Client{},
		fetchTimeout: jwksFetchTimeout,
	}
}

// auth0Keys is the key cache that ValidateToken uses.
var auth0Keys = newJWKSCache()

// keySet returns the key set to verify a token that names key ID kid. The
// returned set is not guaranteed to hold kid: the caller rejects the token if
// it does not. A stored set is never modified, so callers may read the returned
// set without a lock.
//
// A refresh starts when there is no set, when the set is older than jwksTTL, or
// when the set does not hold kid and jwksUnknownKidInterval has passed since
// its fetch. No refresh starts within jwksFailureBackoff of a failed one.
//
// When the fetch fails, the previous set is still returned while it is younger
// than jwksMaxStale. After that, or with no previous set, keySet returns an
// error.
func (c *jwksCache) keySet(domain, kid string) (*JWKS, error) {
	c.mu.Lock()

	now := c.now()
	keys, _ := c.staleOrError(now, nil) // nil if there is no usable set
	fresh := keys != nil && now.Sub(c.fetchedAt) < jwksTTL
	known := keys != nil && hasKey(keys, kid)

	switch {
	case fresh && known:
		c.mu.Unlock()
		return keys, nil
	case fresh && now.Sub(c.fetchedAt) < jwksUnknownKidInterval:
		// Unknown key ID, but the set was fetched too recently to be out of date.
		c.mu.Unlock()
		return keys, nil
	case domain == "":
		c.mu.Unlock()
		return nil, errors.New("AUTH0_DOMAIN is not configured")
	case c.inflight == nil && c.lastErr != nil && now.Sub(c.failedAt) < jwksFailureBackoff:
		err := c.lastErr
		c.mu.Unlock()
		if keys != nil {
			return keys, nil
		}
		return nil, err
	}

	call := c.inflight
	if call == nil {
		call = &jwksFetch{done: make(chan struct{})}
		c.inflight = call
		go c.run(call, domain)
	}

	if known {
		// The refresh continues without this request.
		c.mu.Unlock()
		return keys, nil
	}

	if c.onWait != nil {
		c.onWait()
	}
	c.mu.Unlock()

	<-call.done
	return call.keys, call.err
}

// run performs the fetch for call and publishes its result to the cache and to
// every request that waits on call. It runs on its own goroutine, so it is not
// tied to the request that started it: that request going away cannot fail the
// others. fetchTimeout bounds it instead.
func (c *jwksCache) run(call *jwksFetch, domain string) {
	fetched, err := (*JWKS)(nil), errors.New("JWKS fetch did not complete")

	// Deferred so that it also runs if the fetch panics: the panic becomes a
	// failed fetch, the waiters are released, and a later request can retry.
	defer func() {
		if r := recover(); r != nil {
			fetched, err = nil, fmt.Errorf("JWKS fetch panicked: %v", r)
		}

		c.mu.Lock()
		now := c.now()
		if err == nil {
			c.keys, c.fetchedAt = fetched, now
			c.lastErr = nil
			call.keys = fetched
		} else {
			log.Printf("JWKS refresh failed: %v", err)
			c.failedAt, c.lastErr = now, err
			call.keys, call.err = c.staleOrError(now, err)
		}
		c.inflight = nil
		c.mu.Unlock()
		close(call.done)
	}()

	fetched, err = c.fetch(domain)
}

// staleOrError is the answer when no usable fetch result exists: the previous
// key set while it is inside the stale bound, and cause otherwise. The caller
// must hold c.mu.
func (c *jwksCache) staleOrError(now time.Time, cause error) (*JWKS, error) {
	if c.keys != nil && now.Sub(c.fetchedAt) < jwksMaxStale {
		return c.keys, nil
	}
	return nil, cause
}

// fetch downloads the key set. It returns an error for anything other than a
// 200 response that holds a well-formed set with at least one key, so a broken
// answer never replaces a good set.
func (c *jwksCache) fetch(domain string) (*JWKS, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.fetchTimeout)
	defer cancel()

	jwksURL := fmt.Sprintf("https://%s/.well-known/jwks.json", domain)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build JWKS request for %s: %w", jwksURL, err)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch JWKS from %s: %w", jwksURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("JWKS endpoint returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read JWKS response: %w", err)
	}
	if len(body) > jwksMaxBodyBytes {
		return nil, fmt.Errorf("JWKS response is larger than %d bytes", jwksMaxBodyBytes)
	}

	var jwks JWKS
	if err := json.Unmarshal(body, &jwks); err != nil {
		return nil, fmt.Errorf("failed to decode JWKS response: %w", err)
	}
	if len(jwks.Keys) == 0 {
		return nil, errors.New("JWKS response holds no keys")
	}

	return &jwks, nil
}

// findCert returns the certificate published for kid. A key with no x5c entry
// is unusable, so it counts as absent.
func findCert(jwks *JWKS, kid string) (string, bool) {
	for _, key := range jwks.Keys {
		if key.Kid == kid && len(key.X5c) > 0 {
			return key.X5c[0], true
		}
	}
	return "", false
}

func hasKey(jwks *JWKS, kid string) bool {
	_, ok := findCert(jwks, kid)
	return ok
}

func getKeyFromJWKS(jwks *JWKS, kid string) (string, error) {
	cert, ok := findCert(jwks, kid)
	if !ok {
		return "", errors.New("unable to find key")
	}
	return "-----BEGIN CERTIFICATE-----\n" + cert + "\n-----END CERTIFICATE-----", nil
}
