package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

const testFrontend = "https://rally.example"

// newEngine is the engine the server really runs, so these checks cover the
// production middleware order and not a copy of it.
func testEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := newEngine(func(c *gin.Context) { c.Next() }, testFrontend)
	r.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	api := r.Group("/api")
	api.GET("/ok", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	api.GET("/panic", func(c *gin.Context) { panic("boom") })
	return r
}

func serve(method, path string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	testEngine().ServeHTTP(w, req)
	return w
}

func TestServerEngine_SendsNoStoreOnEveryResponse(t *testing.T) {
	origin := map[string]string{"Origin": testFrontend}
	cases := []struct {
		name   string
		path   string
		status int
	}{
		{"API success", "/api/ok", http.StatusOK},
		{"API handler panic", "/api/panic", http.StatusInternalServerError},
		{"unknown API path", "/api/no-such-route", http.StatusNotFound},
		{"health check", "/health", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(http.MethodGet, tc.path, origin)
			if w.Code != tc.status {
				t.Fatalf("expected status %d, got %d", tc.status, w.Code)
			}
			if got := w.Header().Values("Cache-Control"); len(got) != 1 || got[0] != "no-store" {
				t.Fatalf("expected exactly Cache-Control: no-store, got %q", got)
			}
		})
	}
}

func TestServerEngine_StillAnswersCORSPreflight(t *testing.T) {
	w := serve(http.MethodOptions, "/api/ok", map[string]string{
		"Origin":                         testFrontend,
		"Access-Control-Request-Method":  "POST",
		"Access-Control-Request-Headers": "authorization,content-type",
	})

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for a preflight, got %d", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != testFrontend {
		t.Fatalf("expected the frontend origin on the preflight, got %q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Methods"); got == "" {
		t.Fatal("expected the preflight to list the allowed methods")
	}
}
