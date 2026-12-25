package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// The router mirrors the order in cmd/server: NoStore first, then recovery,
// then CORS, then the route groups with their own auth checks.
func noStoreRouter() *gin.Engine {
	r := gin.New()
	r.Use(NoStore())
	r.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ interface{}) {
		c.AbortWithStatus(http.StatusInternalServerError)
	}))
	r.Use(CORS(allowedOrigin))

	api := r.Group("/api")
	api.GET("/ok", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	api.GET("/panic", func(c *gin.Context) { panic("boom") })
	// No user is set on the context, so each check below aborts the request.
	api.GET("/token", RequireValidToken(Auth0Config{}), func(c *gin.Context) { c.Status(http.StatusOK) })
	api.GET("/approved", RequireApproved(), func(c *gin.Context) { c.Status(http.StatusOK) })
	api.GET("/admin", RequireAdmin(), func(c *gin.Context) { c.Status(http.StatusOK) })
	return r
}

func noStoreRequest(method, path string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	noStoreRouter().ServeHTTP(w, req)
	return w
}

func TestNoStore_CoversSuccessAbortPanicAndUnknownRoutes(t *testing.T) {
	origin := map[string]string{"Origin": allowedOrigin}
	cases := []struct {
		name    string
		path    string
		headers map[string]string
		status  int
	}{
		{"success", "/api/ok", origin, http.StatusOK},
		{"missing token aborted by the auth check", "/api/token", origin, http.StatusUnauthorized},
		{"approved check aborts", "/api/approved", origin, http.StatusUnauthorized},
		{"admin check aborts", "/api/admin", origin, http.StatusUnauthorized},
		{"handler panic", "/api/panic", origin, http.StatusInternalServerError},
		{"unknown route", "/api/does-not-exist", origin, http.StatusNotFound},
		{"origin refused by CORS", "/api/ok", map[string]string{"Origin": "https://not-the-frontend.example"}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := noStoreRequest(http.MethodGet, tc.path, tc.headers)
			if w.Code != tc.status {
				t.Fatalf("expected status %d, got %d", tc.status, w.Code)
			}
			if got := w.Header().Values("Cache-Control"); len(got) != 1 || got[0] != "no-store" {
				t.Fatalf("expected exactly Cache-Control: no-store, got %q", got)
			}
		})
	}
}

// Preflight replies are governed by Access-Control-Max-Age, not Cache-Control,
// so no-store must leave the CORS answer itself unchanged.
func TestNoStore_LeavesCORSPreflightWorking(t *testing.T) {
	w := noStoreRequest(http.MethodOptions, "/api/ok", map[string]string{
		"Origin":                         allowedOrigin,
		"Access-Control-Request-Method":  "PUT",
		"Access-Control-Request-Headers": "authorization,content-type",
	})

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for a preflight, got %d", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != allowedOrigin {
		t.Fatalf("expected the frontend origin on the preflight, got %q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Methods"); got == "" {
		t.Fatal("expected the preflight to list the allowed methods")
	}
	if got := w.Header().Get("Access-Control-Allow-Headers"); got == "" {
		t.Fatal("expected the preflight to list the allowed headers")
	}
	if got := w.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected credentials to stay allowed, got %q", got)
	}
}

func TestNoStore_KeepsCORSHeadersOnActualRequests(t *testing.T) {
	w := noStoreRequest(http.MethodGet, "/api/ok", map[string]string{"Origin": allowedOrigin})

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != allowedOrigin {
		t.Fatalf("expected the frontend origin to be echoed back, got %q", got)
	}
}
