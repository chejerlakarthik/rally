package handlers

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/models"
)

// Routes that may be stored by a browser or an intermediary, each with the
// reason. It is empty on purpose: /api/club carries club settings an admin can
// change, and the OpenAPI pages change with each deploy and gain nothing from
// a cache. A route goes here only when it can never carry member data, and its
// handler must then replace the default Cache-Control header itself.
var cacheableAPIRoutes = map[string]string{}

var routeParam = regexp.MustCompile(`:[A-Za-z]+`)

// Every mounted /api route must answer with Cache-Control: no-store whoever
// calls it and whatever the outcome. The paths come from the router itself, so
// a route added later is checked the day it appears. A handler that sets its
// own Cache-Control fails here until the route is classified above.
func TestAPIRouteTable_EveryResponseIsNoStore(t *testing.T) {
	h := newHarness(t)

	identities := []struct {
		name string
		user *models.User
	}{
		{"no user", nil},
		{"pending member", makePending(t)},
		{"approved player", makePlayer(t)},
		{"approved admin", makeAdmin(t)},
	}

	seen := map[int]bool{}
	routes := 0
	for _, route := range h.router.Routes() {
		routes++
		key := route.Method + " " + route.Path
		// A well-formed ID that matches no row, so lookups reach their 404.
		path := routeParam.ReplaceAllString(route.Path, uuid.NewString())
		for _, id := range identities {
			res := h.as(id.user).request(route.Method, path, nil)
			seen[res.Code] = true
			got := res.Header.Values("Cache-Control")
			if _, cacheable := cacheableAPIRoutes[key]; cacheable {
				if len(got) == 1 && got[0] == "no-store" {
					t.Errorf("%s is listed as cacheable but still sends no-store: remove it from cacheableAPIRoutes", key)
				}
				continue
			}
			if len(got) != 1 || got[0] != "no-store" {
				t.Errorf("%s as %s (status %d): expected exactly Cache-Control: no-store, got %q",
					key, id.name, res.Code, got)
			}
		}
	}

	if routes == 0 {
		t.Fatal("no routes mounted on the harness router")
	}
	for key := range cacheableAPIRoutes {
		found := false
		for _, route := range h.router.Routes() {
			if route.Method+" "+route.Path == key {
				found = true
			}
		}
		if !found {
			t.Errorf("cacheableAPIRoutes lists %s, which is not a mounted route", key)
		}
	}
	// The claim covers success and each refusal, so the sweep must have met them.
	for _, code := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		if !seen[code] {
			t.Errorf("the sweep never produced a %d response, so that case is unproven", code)
		}
	}
}

// A path that matches no route is answered by the engine, outside every group.
func TestAPIRouteTable_UnknownPathIsNoStore(t *testing.T) {
	h := newHarness(t)

	res := h.as(makePlayer(t)).get("/api/no-such-route").expect(http.StatusNotFound)
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on an unknown path, got %q", got)
	}
}
