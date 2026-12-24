package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
)

// KAR-15: an approved member must never receive another member's contact data
// or identity-provider subject, on any read, at any nesting depth.
//
// This test is the completion check for that rule and the thing that keeps it
// true. It seeds members who each carry distinctive sentinel values, fills every
// kind of record that can nest a member, then calls every mounted GET route and
// inspects the JSON.
//
// The route list comes from the mounted router, not from this file. A GET route
// that is not classified below fails the test, so a new read cannot ship without
// someone deciding which group it belongs to.

// contactKeys are the JSON keys that carry contact data or an identity subject.
var contactKeys = []string{"email", "phone_number", "auth0_id"}

type sentinelMember struct {
	user  *models.User
	email string
	phone string
	sub   string
	// names are email addresses stored as this member's name and nickname.
	names []string
}

func (m sentinelMember) values() []string {
	return append([]string{m.email, m.phone, m.sub}, m.names...)
}

var sentinelSeq int

func makeSentinelMember(t *testing.T, name string, role models.UserRole, status models.MembershipStatus) sentinelMember {
	t.Helper()
	sentinelSeq++
	tag := fmt.Sprintf("%s%d", strings.ToLower(strings.Fields(name)[0]), sentinelSeq)
	m := sentinelMember{
		email: tag + "-leak@sentinel.invalid",
		phone: fmt.Sprintf("+614990%05d", sentinelSeq),
		sub:   "auth0|sentinel-subject-" + tag,
	}
	user := models.User{
		Auth0ID: m.sub, Email: m.email, PhoneNumber: m.phone, Name: name,
		ProfilePicture: "https://pictures.invalid/" + tag + ".png",
		Role:           role, MembershipStatus: status,
	}
	if err := database.DB.Create(&user).Error; err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	if user.IsApproved() {
		if _, err := services.NewLedgerService().EnsurePlayerAccount(user.ID, user.DisplayName()); err != nil {
			t.Fatalf("account for %s: %v", name, err)
		}
	}
	m.user = &user
	return m
}

// exposureScenario is one club with something in every member-bearing table.
type exposureScenario struct {
	h                                     *harness
	admin, caller, victim, third, fourth  sentinelMember
	pending, invited, removed             sentinelMember
	upcoming, past, cancelled             *models.Session
	settlementTxn, topupTxn               string
	gameID                                string
	callerNotification, adminNotification string
	everyone                              []sentinelMember
}

func newExposureScenario(t *testing.T) *exposureScenario {
	t.Helper()
	h := newHarness(t)
	api := h.router.Group("/api")
	mountExpenses(h) // also mounts the assistant
	mountSharedExpenses(h)
	NewGameHandler(services.NewGameService()).RegisterRoutes(api)

	s := &exposureScenario{h: h}
	s.admin = makeSentinelMember(t, "Avery Admin", models.RoleAdmin, models.MembershipApproved)
	s.caller = makeSentinelMember(t, "Casey Caller", models.RolePlayer, models.MembershipApproved)
	s.victim = makeSentinelMember(t, "Vic Victim", models.RolePlayer, models.MembershipApproved)
	// The other member's stored name and nickname are email addresses, written
	// straight to the row the way a direct SQL fix or an import could, past the
	// validation every form applies. They appear in the roster, as a player, a
	// guest payer, a settlement line, a game, a top-up and a shared expense
	// below, and must not reach another member through any of them.
	s.victim.names = []string{"vic.fullname-leak@names.invalid", "vic.nickname-leak@names.invalid"}
	if err := database.DB.Model(&models.User{}).Where("id = ?", s.victim.user.ID).
		Updates(map[string]any{"name": s.victim.names[0], "nickname": s.victim.names[1]}).Error; err != nil {
		t.Fatal(err)
	}
	s.victim.user.Name, s.victim.user.Nickname = s.victim.names[0], s.victim.names[1]
	s.third = makeSentinelMember(t, "Toni Third", models.RolePlayer, models.MembershipApproved)
	s.fourth = makeSentinelMember(t, "Fran Fourth", models.RolePlayer, models.MembershipApproved)
	s.pending = makeSentinelMember(t, "Pat Pending", models.RolePending, models.MembershipPending)
	s.removed = makeSentinelMember(t, "Remy Removed", models.RolePlayer, models.MembershipRemoved)

	// An unclaimed invite, made the way an admin makes one.
	s.invited = sentinelMember{email: "invited-leak@sentinel.invalid", phone: "+61499099999"}
	var invited struct {
		ID uuid.UUID `json:"id"`
	}
	h.as(s.admin.user).post("/api/admin/users", map[string]any{
		"email": s.invited.email, "name": "Ira Invited", "phone_number": s.invited.phone,
	}).expect(http.StatusCreated).decode(&invited)
	var invitedRow models.User
	if err := database.DB.First(&invitedRow, "id = ?", invited.ID).Error; err != nil {
		t.Fatal(err)
	}
	s.invited.user, s.invited.sub = &invitedRow, invitedRow.Auth0ID

	s.everyone = []sentinelMember{s.admin, s.caller, s.victim, s.third, s.fourth, s.pending, s.invited, s.removed}

	// An upcoming session with member RSVPs and a guest hosted by the victim.
	s.upcoming = makeSession(t, s.admin.user.ID, 1)
	for _, m := range []sentinelMember{s.caller, s.victim, s.third} {
		h.as(m.user).post("/api/sessions/"+s.upcoming.ID.String()+"/rsvp", map[string]string{"status": "in"}).expect(http.StatusOK)
	}
	h.as(s.admin.user).post("/api/admin/sessions/"+s.upcoming.ID.String()+"/guests", map[string]any{
		"guest_name": "Gus Guest", "charged_to_user_id": s.victim.user.ID, "status": "in",
	}).expect(http.StatusOK)

	// A cancelled upcoming session.
	s.cancelled = makeSession(t, s.admin.user.ID, 1)
	h.as(s.victim.user).post("/api/sessions/"+s.cancelled.ID.String()+"/rsvp", map[string]string{"status": "in"}).expect(http.StatusOK)
	h.as(s.admin.user).post("/api/admin/sessions/"+s.cancelled.ID.String()+"/guests", map[string]any{
		"guest_name": "Gia Guest", "charged_to_user_id": s.victim.user.ID, "status": "in",
	}).expect(http.StatusOK)
	h.as(s.admin.user).post("/api/admin/sessions/"+s.cancelled.ID.String()+"/cancel", map[string]string{"reason": "Hall closed"}).expect(http.StatusOK)

	// A played session with RSVPs, a game and a settlement.
	s.past = pastSession(t, h, s.admin.user)
	four := []sentinelMember{s.caller, s.victim, s.third, s.fourth}
	lines := []map[string]any{}
	for _, m := range four {
		rsvp := models.RSVP{SessionID: s.past.ID, UserID: m.user.ID, Status: models.RSVPStatusIn}
		if err := database.DB.Create(&rsvp).Error; err != nil {
			t.Fatal(err)
		}
		lines = append(lines, map[string]any{"user_id": m.user.ID.String(), "in_base": true})
	}
	var game struct {
		ID string `json:"id"`
	}
	h.as(s.caller.user).post("/api/sessions/"+s.past.ID.String()+"/games", map[string]any{
		"team_a": []uuid.UUID{s.caller.user.ID, s.victim.user.ID}, "team_b": []uuid.UUID{s.third.user.ID, s.fourth.user.ID},
		"score_a": 21, "score_b": 17, "request_id": uuid.NewString(),
	}).expect(http.StatusCreated).decode(&game)
	s.gameID = game.ID
	var settled struct {
		Settlement models.Settlement `json:"settlement"`
	}
	h.as(s.admin.user).post("/api/admin/sessions/"+s.past.ID.String()+"/settle", map[string]any{"lines": lines}).
		expect(http.StatusCreated).decode(&settled)
	s.settlementTxn = settled.Settlement.TransactionID.String()

	// Money that names the victim: a top-up and a shared expense they paid.
	s.topupTxn = topup(t, h, s.admin.user, s.victim.user, 5000)
	expense := sharedExpenseBody(s.victim.user, s.victim.user, s.caller.user)
	var preview services.SharedExpensePreview
	h.as(s.admin.user).post("/api/admin/expenses/preview", expense).expect(http.StatusOK).decode(&preview)
	expense["expected_preview"], expense["request_id"] = preview.Fingerprint, uuid.New()
	h.as(s.admin.user).post("/api/admin/expenses", expense).expect(http.StatusCreated)

	// An announcement, which also gives every approved member a notification.
	h.as(s.admin.user).post("/api/admin/announcements", map[string]string{
		"request_id": uuid.NewString(), "title": "Courts closed Friday", "body": "The venue is resurfacing the floor.",
	}).expect(http.StatusCreated)
	s.callerNotification = firstNotificationID(t, h, s.caller.user)
	s.adminNotification = firstNotificationID(t, h, s.admin.user)
	return s
}

func firstNotificationID(t *testing.T, h *harness, user *models.User) string {
	t.Helper()
	var items []struct {
		ID string `json:"id"`
	}
	h.as(user).get("/api/users/me/notifications/history").expect(http.StatusOK).decode(&items)
	if len(items) == 0 {
		t.Fatalf("no notification history for %s", user.Name)
	}
	return items[0].ID
}

// routeProbe says how to call one mounted GET route. urls returns one or more
// concrete requests, so a route with query-driven branches has each one read.
// mentionsVictim marks routes whose seeded response must name the victim: it
// proves the body is not empty, so "nothing leaked" is not "nothing returned".
type routeProbe struct {
	urls           func(s *exposureScenario) []string
	mentionsVictim bool
}

func fixed(urls ...string) func(*exposureScenario) []string {
	return func(*exposureScenario) []string { return urls }
}

// publicRoutes carry no member data at all.
var publicRoutes = map[string]bool{
	"/api/club": true, "/api/openapi": true, "/api/openapi/index.html": true, "/api/openapi/openapi.yaml": true,
}

// selfRoutes return the caller's own record. The caller's own email and phone
// are permitted here and nowhere else.
var selfRoutes = map[string]routeProbe{
	"/api/users/me": {urls: fixed("/api/users/me")},
}

// memberReads is every other GET route an approved member can call. None may
// carry a contact key or any member's sentinel value, the caller's included.
var memberReads = map[string]routeProbe{
	"/api/users": {urls: fixed("/api/users"), mentionsVictim: true},

	"/api/sessions":           {urls: fixed("/api/sessions"), mentionsVictim: true},
	"/api/sessions/cancelled": {urls: fixed("/api/sessions/cancelled"), mentionsVictim: true},
	"/api/sessions/history":   {urls: fixed("/api/sessions/history")},
	"/api/sessions/unsettled": {urls: fixed("/api/sessions/unsettled")},
	"/api/sessions/:id": {mentionsVictim: true, urls: func(s *exposureScenario) []string {
		return []string{"/api/sessions/" + s.upcoming.ID.String(), "/api/sessions/" + s.past.ID.String()}
	}},
	"/api/sessions/:id/rsvp/me": {urls: func(s *exposureScenario) []string {
		return []string{"/api/sessions/" + s.upcoming.ID.String() + "/rsvp/me"}
	}},
	"/api/sessions/:id/settlement": {mentionsVictim: true, urls: func(s *exposureScenario) []string {
		return []string{"/api/sessions/" + s.past.ID.String() + "/settlement"}
	}},

	"/api/sessions/:id/games": {mentionsVictim: true, urls: func(s *exposureScenario) []string {
		return []string{"/api/sessions/" + s.past.ID.String() + "/games"}
	}},
	"/api/games/players": {urls: fixed("/api/games/players"), mentionsVictim: true},
	"/api/games/head-to-head": {mentionsVictim: true, urls: func(s *exposureScenario) []string {
		return []string{"/api/games/head-to-head?team_a=" + s.caller.user.ID.String() + "&team_b=" + s.third.user.ID.String()}
	}},
	"/api/games/:gameId/revisions": {urls: func(s *exposureScenario) []string {
		return []string{"/api/games/" + s.gameID + "/revisions"}
	}},

	"/api/accounts":            {urls: fixed("/api/accounts"), mentionsVictim: true},
	"/api/accounts/me":         {urls: fixed("/api/accounts/me")},
	"/api/accounts/me/spend":   {urls: fixed("/api/accounts/me/spend", "/api/accounts/me/spend?scope=all")},
	"/api/accounts/me/entries": {urls: fixed("/api/accounts/me/entries")},
	"/api/accounts/entries":    {urls: fixed("/api/accounts/entries", "/api/accounts/entries?scope=all", "/api/accounts/entries?scope=all&type=topup")},
	"/api/accounts/activity":   {urls: fixed("/api/accounts/activity", "/api/accounts/activity?scope=all", "/api/accounts/activity?scope=all&type=topup")},
	"/api/position":            {urls: fixed("/api/position")},

	"/api/users/me/notifications":         {urls: fixed("/api/users/me/notifications")},
	"/api/users/me/notifications/history": {urls: fixed("/api/users/me/notifications/history")},
	"/api/users/me/push-devices":          {urls: fixed("/api/users/me/push-devices")},
	"/api/notifications/:id": {urls: func(s *exposureScenario) []string {
		return []string{"/api/notifications/" + s.callerNotification}
	}},

	"/api/assistant/status": {urls: fixed("/api/assistant/status")},
}

// adminReads is every GET under /api/admin. contact marks the member-management
// routes that exist to show an admin a member's email and phone. No admin route
// returns an identity-provider subject.
var adminReads = map[string]struct {
	routeProbe
	contact bool
}{
	"/api/admin/users":         {routeProbe{urls: fixed("/api/admin/users"), mentionsVictim: true}, true},
	"/api/admin/join-requests": {routeProbe{urls: fixed("/api/admin/join-requests")}, true},
	"/api/admin/users/:id/invitation": {routeProbe{urls: func(s *exposureScenario) []string {
		return []string{"/api/admin/users/" + s.invited.user.ID.String() + "/invitation"}
	}}, true},
	"/api/admin/users/:id/push-notifications": {routeProbe{urls: func(s *exposureScenario) []string {
		return []string{"/api/admin/users/" + s.victim.user.ID.String() + "/push-notifications"}
	}}, false},
	"/api/admin/sessions/:id/rsvp-reminder": {routeProbe{urls: func(s *exposureScenario) []string {
		return []string{"/api/admin/sessions/" + s.upcoming.ID.String() + "/rsvp-reminder"}
	}}, false},
	"/api/admin/notifications/:id/delivery": {routeProbe{urls: func(s *exposureScenario) []string {
		return []string{"/api/admin/notifications/" + s.adminNotification + "/delivery"}
	}}, false},
	"/api/admin/transactions/:id/amend": {routeProbe{urls: func(s *exposureScenario) []string {
		return []string{"/api/admin/transactions/" + s.settlementTxn + "/amend", "/api/admin/transactions/" + s.topupTxn + "/amend"}
	}}, false},
	"/api/admin/asset-purchases":     {routeProbe{urls: fixed("/api/admin/asset-purchases")}, false},
	"/api/admin/balance-corrections": {routeProbe{urls: fixed("/api/admin/balance-corrections")}, false},
	"/api/admin/position":            {routeProbe{urls: fixed("/api/admin/position")}, false},
	"/api/admin/position/integrity":  {routeProbe{urls: fixed("/api/admin/position/integrity")}, false},
}

// legacyAuth0IDRoutes are the admin lists that keep an auth0_id key for clients
// older than the KAR-15 release. See models.AdminMemberDetail.
var legacyAuth0IDRoutes = map[string]bool{"/api/admin/users": true, "/api/admin/join-requests": true}

// jsonKeys collects every object key in a JSON document, at any depth, with
// the values found under it.
func jsonKeys(t *testing.T, body []byte) map[string][]any {
	t.Helper()
	keys := map[string][]any{}
	if len(bytes.TrimSpace(body)) == 0 {
		return keys
	}
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return keys // not JSON (the OpenAPI page); the raw sentinel scan still applies
	}
	var walk func(any)
	walk = func(v any) {
		switch node := v.(type) {
		case map[string]any:
			for k, child := range node {
				keys[k] = append(keys[k], child)
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(doc)
	return keys
}

// exposures lists what a body gives away. allowedKeys and allowedValues are
// what this route is explicitly permitted to return.
func (s *exposureScenario) exposures(t *testing.T, body []byte, allowedKeys []string, allowedValues []string) []string {
	t.Helper()
	allowed := map[string]bool{}
	for _, v := range append(append([]string{}, allowedKeys...), allowedValues...) {
		allowed[v] = true
	}
	var found []string
	keys := jsonKeys(t, body)
	for _, key := range contactKeys {
		if _, present := keys[key]; present && !allowed[key] {
			found = append(found, "key "+key)
		}
	}
	for _, m := range s.everyone {
		for _, value := range m.values() {
			if value != "" && !allowed[value] && bytes.Contains(body, []byte(value)) {
				found = append(found, fmt.Sprintf("%s's %s", m.user.Name, value))
			}
		}
	}
	sort.Strings(found)
	return found
}

func TestMemberReads_NeverCarryContactDataOrIdentitySubjects(t *testing.T) {
	s := newExposureScenario(t)
	h := s.h

	seen := map[string]bool{}
	for _, route := range h.router.Routes() {
		if route.Method != http.MethodGet {
			continue
		}
		seen[route.Path] = true
		_, isSelf := selfRoutes[route.Path]
		_, isMember := memberReads[route.Path]
		_, isAdmin := adminReads[route.Path]
		switch {
		case publicRoutes[route.Path], isSelf, isMember, isAdmin:
		default:
			t.Errorf("GET %s is not classified. Add it to publicRoutes, selfRoutes, memberReads or adminReads in this file, so its JSON is checked for member contact data.", route.Path)
		}
		if strings.HasPrefix(route.Path, "/api/admin") != isAdmin {
			t.Errorf("GET %s: only routes under /api/admin belong in adminReads, and all of them do", route.Path)
		}
	}
	for _, table := range []map[string]routeProbe{selfRoutes, memberReads} {
		for path := range table {
			if !seen[path] {
				t.Errorf("GET %s is classified but no longer mounted; remove it from this file", path)
			}
		}
	}
	for path := range adminReads {
		if !seen[path] {
			t.Errorf("GET %s is classified but no longer mounted; remove it from this file", path)
		}
	}

	t.Run("a name that is an email address reaches members cut at the @", func(t *testing.T) {
		var roster []struct {
			ID          uuid.UUID `json:"id"`
			Name        string    `json:"name"`
			Nickname    string    `json:"nickname"`
			DisplayName string    `json:"display_name"`
		}
		h.as(s.caller.user).get("/api/users").expect(http.StatusOK).decode(&roster)
		for _, row := range roster {
			if row.ID != s.victim.user.ID {
				continue
			}
			if row.Name != "vic.fullname-leak" || row.Nickname != "vic.nickname-leak" || row.DisplayName != "vic.nickname-leak" {
				t.Errorf("/api/users: name %q nickname %q display_name %q", row.Name, row.Nickname, row.DisplayName)
			}
		}
		var balances struct {
			Items []struct {
				UserID uuid.UUID `json:"user_id"`
				Name   string    `json:"name"`
			} `json:"items"`
		}
		h.as(s.caller.user).get("/api/accounts").expect(http.StatusOK).decode(&balances)
		for _, row := range balances.Items {
			if row.UserID == s.victim.user.ID && row.Name != "vic.nickname-leak" {
				t.Errorf("/api/accounts: name %q, want the SQL display name cut at the @", row.Name)
			}
		}
	})

	t.Run("member reads", func(t *testing.T) {
		for path, probe := range memberReads {
			for _, url := range probe.urls(s) {
				res := h.as(s.caller.user).get(url)
				if res.Code != http.StatusOK {
					t.Errorf("GET %s: status %d, so nothing was inspected: %s", url, res.Code, res.Body)
					continue
				}
				if found := s.exposures(t, res.Body, nil, nil); len(found) > 0 {
					t.Errorf("LEAK GET %s (%s): %s", path, url, strings.Join(found, "; "))
				}
				// The old-client shim puts membership_status on the roster and
				// nowhere else a member can read.
				if _, present := jsonKeys(t, res.Body)["membership_status"]; present && path != "/api/users" {
					t.Errorf("GET %s (%s): membership_status is permitted on /api/users only", path, url)
				}
			}
			if probe.mentionsVictim {
				res := h.as(s.caller.user).get(probe.urls(s)[0])
				if !bytes.Contains(res.Body, []byte(s.victim.user.ID.String())) {
					t.Errorf("GET %s: the seeded response does not mention the other member, so this check proves nothing: %s", path, res.Body)
				}
			}
		}
	})

	t.Run("public routes", func(t *testing.T) {
		for path := range publicRoutes {
			res := h.as(s.caller.user).get(path)
			if found := s.exposures(t, res.Body, nil, nil); len(found) > 0 {
				t.Errorf("LEAK GET %s: %s", path, strings.Join(found, "; "))
			}
		}
	})

	t.Run("self routes return only the caller's own contact data", func(t *testing.T) {
		own := []string{s.caller.email, s.caller.phone}
		for path, probe := range selfRoutes {
			for _, url := range probe.urls(s) {
				res := h.as(s.caller.user).get(url).expect(http.StatusOK)
				if found := s.exposures(t, res.Body, []string{"email", "phone_number"}, own); len(found) > 0 {
					t.Errorf("LEAK GET %s: %s", path, strings.Join(found, "; "))
				}
				for _, value := range own {
					if !bytes.Contains(res.Body, []byte(value)) {
						t.Errorf("GET %s: the caller's own %s is missing, so the profile screen cannot show it", path, value)
					}
				}
			}
		}
		// The two writes that answer with the caller's record follow the same rule.
		for name, res := range map[string]*response{
			"PUT /api/users/me":       h.as(s.caller.user).put("/api/users/me", map[string]string{"nickname": "Case"}),
			"POST /api/auth/callback": h.as(s.caller.user).post("/api/auth/callback", map[string]string{"name": "Casey Caller"}),
		} {
			res.expect(http.StatusOK)
			if found := s.exposures(t, res.Body, []string{"email", "phone_number"}, own); len(found) > 0 {
				t.Errorf("LEAK %s: %s", name, strings.Join(found, "; "))
			}
			if !bytes.Contains(res.Body, []byte(s.caller.email)) {
				t.Errorf("%s: the caller's own email is missing", name)
			}
		}
	})

	t.Run("member writes answer in the public shape", func(t *testing.T) {
		url := "/api/sessions/" + s.upcoming.ID.String() + "/rsvp"
		for name, res := range map[string]*response{
			"POST " + url: h.as(s.caller.user).post(url, map[string]string{"status": "maybe"}),
			"PUT " + url:  h.as(s.caller.user).put(url, map[string]string{"status": "in"}),
		} {
			res.expect(http.StatusOK)
			if found := s.exposures(t, res.Body, nil, nil); len(found) > 0 {
				t.Errorf("LEAK %s: %s", name, strings.Join(found, "; "))
			}
		}
	})

	t.Run("admin routes", func(t *testing.T) {
		for path, probe := range adminReads {
			for _, url := range probe.urls(s) {
				// A member who is not an admin gets nothing from any of them.
				h.as(s.caller.user).get(url).expect(http.StatusForbidden)

				res := h.as(s.admin.user).get(url)
				if res.Code != http.StatusOK {
					t.Errorf("GET %s as admin: status %d, so nothing was inspected: %s", url, res.Code, res.Body)
					continue
				}
				var allowedKeys, allowedValues []string
				if probe.contact {
					allowedKeys = []string{"email", "phone_number"}
					for _, m := range s.everyone {
						allowedValues = append(allowedValues, m.email, m.phone)
						// Admin member management shows the stored name as it is.
						allowedValues = append(allowedValues, m.names...)
					}
				}
				// The old-client shim keeps an auth0_id key on the two member
				// lists. It may hold the fixed placeholder or nothing, never a
				// subject: the sentinel scan below still covers every real one.
				if legacyAuth0IDRoutes[path] {
					allowedKeys = append(allowedKeys, "auth0_id")
					for _, value := range jsonKeys(t, res.Body)["auth0_id"] {
						if value != "" && value != models.LegacyInvitePlaceholder {
							t.Errorf("LEAK GET %s as admin: auth0_id carries %v", path, value)
						}
					}
				}
				if found := s.exposures(t, res.Body, allowedKeys, allowedValues); len(found) > 0 {
					t.Errorf("LEAK GET %s as admin (%s): %s", path, url, strings.Join(found, "; "))
				}
			}
		}
	})

	t.Run("admin member management still shows email and phone", func(t *testing.T) {
		type member struct {
			ID          uuid.UUID `json:"id"`
			Name        string    `json:"name"`
			DisplayName string    `json:"display_name"`
			Email       string    `json:"email"`
			PhoneNumber string    `json:"phone_number"`
			HasSignedIn *bool     `json:"has_signed_in"`
			Auth0ID     *string   `json:"auth0_id"`
		}
		find := func(list []member, want sentinelMember) member {
			t.Helper()
			for _, m := range list {
				if m.ID == want.user.ID {
					return m
				}
			}
			t.Fatalf("%s is missing from the list", want.user.Name)
			return member{}
		}

		var roll []member
		h.as(s.admin.user).get("/api/admin/users").expect(http.StatusOK).decode(&roll)
		for _, want := range []sentinelMember{s.victim, s.invited, s.removed, s.pending} {
			got := find(roll, want)
			if got.Email != want.email || got.PhoneNumber != want.phone {
				t.Errorf("/api/admin/users: %s has email %q phone %q, want %q %q", want.user.Name, got.Email, got.PhoneNumber, want.email, want.phone)
			}
			if got.HasSignedIn == nil || *got.HasSignedIn != want.user.HasSignedIn() {
				t.Errorf("/api/admin/users: %s has_signed_in = %v, want %v", want.user.Name, got.HasSignedIn, want.user.HasSignedIn())
			}
			legacy := ""
			if !want.user.HasSignedIn() {
				legacy = models.LegacyInvitePlaceholder
			}
			if got.Auth0ID == nil || *got.Auth0ID != legacy {
				t.Errorf("/api/admin/users: %s auth0_id = %v, want the old-client placeholder %q", want.user.Name, got.Auth0ID, legacy)
			}
		}

		// An admin sees the stored name, so a bad row can be found and fixed,
		// but the display name is cut like everywhere else.
		if got := find(roll, s.victim); got.Name != s.victim.names[0] || got.DisplayName != "vic.nickname-leak" {
			t.Errorf("/api/admin/users: name %q display_name %q for the member whose name is an address", got.Name, got.DisplayName)
		}

		var requests []member
		h.as(s.admin.user).get("/api/admin/join-requests").expect(http.StatusOK).decode(&requests)
		if got := find(requests, s.pending); got.Email != s.pending.email {
			t.Errorf("/api/admin/join-requests: email %q, want %q", got.Email, s.pending.email)
		}

		// The writes an admin makes answer with the same record.
		var updated member
		h.as(s.admin.user).put("/api/admin/users/"+s.victim.user.ID.String(), map[string]string{"nickname": "Vee"}).
			expect(http.StatusOK).decode(&updated)
		if updated.Email != s.victim.email || updated.PhoneNumber != s.victim.phone {
			t.Errorf("PUT /api/admin/users/:id: email %q phone %q", updated.Email, updated.PhoneNumber)
		}
		if updated.Auth0ID == nil || *updated.Auth0ID != "" {
			t.Errorf("PUT /api/admin/users/:id: auth0_id = %v, want an empty string for a signed-in member", updated.Auth0ID)
		}
	})

	t.Run("old-client shim: the roster marks every row approved, and only the roster", func(t *testing.T) {
		var roster []map[string]any
		h.as(s.caller.user).get("/api/users").expect(http.StatusOK).decode(&roster)
		if len(roster) == 0 {
			t.Fatal("empty roster")
		}
		for _, row := range roster {
			if row["membership_status"] != "approved" {
				t.Errorf("/api/users: membership_status = %v for %v, want approved", row["membership_status"], row["name"])
			}
			if len(row) != 6 {
				t.Errorf("/api/users: row has keys beyond the public shape and the shim: %v", row)
			}
		}
		// The caller's own record never needed the key and does not get it.
		me := h.as(s.caller.user).get("/api/users/me").expect(http.StatusOK)
		if _, present := jsonKeys(t, me.Body)["auth0_id"]; present {
			t.Error("/api/users/me carries an auth0_id key")
		}
	})
}

// The harness mounts routes by hand, so a GET route added to the server but not
// to the harness would escape the test above. This compares the two by reading
// the server's registration source.
func TestHarnessMountsEveryServerGETRoute(t *testing.T) {
	source, err := os.ReadFile("../../cmd/server/main.go")
	if err != nil {
		t.Fatalf("read server routes: %v", err)
	}
	s := newExposureScenario(t)
	mounted := map[string]bool{}
	for _, route := range s.h.router.Routes() {
		if route.Method == http.MethodGet {
			mounted[route.Path] = true
		}
	}

	prefixes := map[string]string{"api": "/api", "registration": "/api", "protected": "/api", "approved": "/api", "admin": "/api/admin"}
	// The harness serves the OpenAPI document under another file name, and
	// /health is the bare liveness probe outside /api.
	exempt := map[string]bool{"/api/openapi/spec.yaml": true}
	literal := regexp.MustCompile(`\b(\w+)\.GET\("([^"]+)"`)
	found := 0
	for _, match := range literal.FindAllStringSubmatch(string(source), -1) {
		prefix, known := prefixes[match[1]]
		if !known {
			if match[1] == "r" {
				continue
			}
			t.Errorf("cmd/server/main.go registers GET %s on unknown group %q; teach this test its prefix", match[2], match[1])
			continue
		}
		found++
		if path := prefix + match[2]; !mounted[path] && !exempt[path] {
			t.Errorf("GET %s is registered in cmd/server/main.go but not mounted by the test harness, so its JSON is unchecked", path)
		}
	}
	if found == 0 {
		t.Fatal("found no GET routes in cmd/server/main.go; the pattern no longer matches")
	}

	// Handlers that register their own routes must be mounted here too.
	harness, err := os.ReadFile("harness_test.go")
	if err != nil {
		t.Fatal(err)
	}
	here, err := os.ReadFile("member_data_exposure_test.go")
	if err != nil {
		t.Fatal(err)
	}
	expenses, _ := os.ReadFile("expenses_test.go")
	shared, _ := os.ReadFile("shared_expenses_test.go")
	testSources := string(harness) + string(here) + string(expenses) + string(shared)
	registrar := regexp.MustCompile(`handlers\.New(\w+Handler)\(|(\w+Handler)\.(Register\w*Routes)\(`)
	for _, match := range registrar.FindAllStringSubmatch(string(source), -1) {
		if match[3] == "" {
			continue
		}
		if !strings.Contains(testSources, "."+match[3]+"(") {
			t.Errorf("cmd/server/main.go calls %s.%s but the test harness does not", match[2], match[3])
		}
	}
	for _, constructor := range []string{"NewExpenseHandler", "NewSharedExpenseHandler", "NewAssistantHandler", "NewGameHandler"} {
		if !strings.Contains(string(source), "handlers."+constructor+"(") {
			t.Errorf("cmd/server/main.go no longer builds %s; update this test", constructor)
		}
	}
}
