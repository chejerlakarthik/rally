package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/utils"
)

// sydneyDate formats a date the way the CreateSession endpoint expects it.
func sydneyDate(daysAhead int) string {
	return utils.NowInSydney().AddDate(0, 0, daysAhead).Format("2006-01-02")
}

// --- join requests --------------------------------------------------------

func TestListJoinRequests_ReturnsPendingUsersOnly(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	pending := makePending(t)
	makePlayer(t)

	var requests []models.MemberDetail
	h.as(admin).get("/api/admin/join-requests").expect(http.StatusOK).decode(&requests)

	if len(requests) != 1 {
		t.Fatalf("expected 1 pending join request, got %d", len(requests))
	}
	if requests[0].ID != pending.ID {
		t.Fatalf("expected the pending user, got %s", requests[0].ID)
	}
}

func TestApproveJoinRequest_PromotesThePendingUserToPlayer(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	pending := makePending(t)

	var approved models.MemberDetail
	h.as(admin).post("/api/admin/join-requests/"+pending.ID.String()+"/approve", nil).
		expect(http.StatusOK).decode(&approved)

	if approved.MembershipStatus != models.MembershipApproved {
		t.Fatalf("expected approved membership, got %s", approved.MembershipStatus)
	}
	if approved.Role != models.RolePlayer {
		t.Fatalf("expected the player role, got %s", approved.Role)
	}
}

func TestApproveJoinRequest_RejectsAnInvalidID(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	h.as(admin).post("/api/admin/join-requests/not-a-uuid/approve", nil).
		expect(http.StatusBadRequest)
}

func TestRejectJoinRequest_MarksTheUserRejected(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	pending := makePending(t)

	var rejected models.MemberDetail
	h.as(admin).post("/api/admin/join-requests/"+pending.ID.String()+"/reject", nil).
		expect(http.StatusOK).decode(&rejected)

	if rejected.MembershipStatus != models.MembershipRejected {
		t.Fatalf("expected rejected membership, got %s", rejected.MembershipStatus)
	}
}

func TestUpdateUserRole_PromotesAPlayerToAdmin(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	var promoted models.MemberDetail
	h.as(admin).put("/api/admin/users/"+player.ID.String()+"/role",
		map[string]string{"role": "admin"}).expect(http.StatusOK).decode(&promoted)

	if promoted.Role != models.RoleAdmin {
		t.Fatalf("expected the admin role, got %s", promoted.Role)
	}
}

func TestUpdateUserRole_RejectsARoleOutsideTheAllowedSet(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	h.as(admin).put("/api/admin/users/"+player.ID.String()+"/role",
		map[string]string{"role": "superuser"}).expect(http.StatusBadRequest)
}

// --- session management ---------------------------------------------------

func TestCreateSession_CalculatesCapacityFromCourts(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	cases := []struct{ courts, want int }{{1, 6}, {2, 10}, {3, 16}}
	for _, tc := range cases {
		var session models.Session
		h.as(admin).post("/api/admin/sessions", map[string]any{
			"title":        "Friday Social",
			"session_date": sydneyDate(14),
			"start_time":   "18:00",
			"end_time":     "20:00",
			"courts":       tc.courts,
		}).expect(http.StatusCreated).decode(&session)

		if session.MaxPlayers != tc.want {
			t.Fatalf("expected %d courts to seat %d, got %d", tc.courts, tc.want, session.MaxPlayers)
		}
	}
}

func TestCreateSession_SetsTheRSVPDeadline50HoursBeforeStart(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	var session models.Session
	h.as(admin).post("/api/admin/sessions", map[string]any{
		"title":        "Friday Social",
		"session_date": sydneyDate(14),
		"start_time":   "18:00",
		"end_time":     "20:00",
		"courts":       2,
	}).expect(http.StatusCreated).decode(&session)

	if session.StartsAt == nil || session.StartsAt.Sub(session.RSVPDeadline) != 50*time.Hour {
		t.Fatalf("expected deadline 50 hours before start, got %v", session.RSVPDeadline)
	}
}

func TestCreateSession_AcceptsAnExplicitRSVPDeadline(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	want := utils.NowInSydney().AddDate(0, 0, 6).Truncate(time.Second)

	var session models.Session
	h.as(admin).post("/api/admin/sessions", map[string]any{
		"title":         "Friday Social",
		"session_date":  sydneyDate(14),
		"start_time":    "18:00",
		"end_time":      "20:00",
		"courts":        2,
		"rsvp_deadline": want.Format(time.RFC3339),
	}).expect(http.StatusCreated).decode(&session)

	if !session.RSVPDeadline.Equal(want) {
		t.Fatalf("expected the deadline %s, got %s",
			want.Format(time.RFC3339), session.RSVPDeadline.Format(time.RFC3339))
	}
}

func TestCreateSession_RejectsAMalformedRSVPDeadline(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	h.as(admin).post("/api/admin/sessions", map[string]any{
		"title":         "Friday Social",
		"session_date":  sydneyDate(14),
		"start_time":    "18:00",
		"end_time":      "20:00",
		"courts":        2,
		"rsvp_deadline": "8 April, sometime after lunch",
	}).expect(http.StatusBadRequest)
}

func TestCreateSession_RejectsAnRSVPDeadlineInThePast(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	past := utils.NowInSydney().AddDate(0, 0, -1)

	h.as(admin).post("/api/admin/sessions", map[string]any{
		"title":         "Friday Social",
		"session_date":  sydneyDate(14),
		"start_time":    "18:00",
		"end_time":      "20:00",
		"courts":        2,
		"rsvp_deadline": past.Format(time.RFC3339),
	}).expect(http.StatusBadRequest)
}

// A session created at short notice has a defaulted deadline that is already
// past. That must not block the admin from creating it.
func TestCreateSession_AllowsShortNoticeWithoutAnExplicitDeadline(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	var session models.Session
	h.as(admin).post("/api/admin/sessions", map[string]any{
		"title":        "Tomorrow Night",
		"session_date": sydneyDate(1),
		"start_time":   "18:00",
		"end_time":     "20:00",
		"courts":       2,
	}).expect(http.StatusCreated).decode(&session)

	if !session.RSVPDeadline.Before(utils.NowInSydney()) {
		t.Fatal("expected the defaulted deadline to be in the past for this fixture")
	}
}

func TestUpdateSession_RejectsAMalformedRSVPDeadline(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 2)

	h.as(admin).put("/api/admin/sessions/"+session.ID.String(), map[string]any{
		"rsvp_deadline": "next Tuesday-ish",
	}).expect(http.StatusBadRequest)
}

func TestUpdateSession_AppliesAnExplicitRSVPDeadline(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 2)

	want := utils.NowInSydney().AddDate(0, 0, 4).Truncate(time.Second)

	var updated models.Session
	h.as(admin).put("/api/admin/sessions/"+session.ID.String(), map[string]any{
		"rsvp_deadline": want.Format(time.RFC3339),
	}).expect(http.StatusOK).decode(&updated)

	if !updated.RSVPDeadline.Equal(want) {
		t.Fatalf("expected the deadline %s, got %s",
			want.Format(time.RFC3339), updated.RSVPDeadline.Format(time.RFC3339))
	}
}

func TestCreateSession_RejectsIncompleteAndOutOfRangeRequests(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "no title",
			body: map[string]any{"session_date": sydneyDate(14), "start_time": "18:00", "end_time": "20:00", "courts": 2},
		},
		{
			name: "no courts",
			body: map[string]any{"title": "x", "session_date": sydneyDate(14), "start_time": "18:00", "end_time": "20:00"},
		},
		{
			name: "more courts than the venue has",
			body: map[string]any{"title": "x", "session_date": sydneyDate(14), "start_time": "18:00", "end_time": "20:00", "courts": 4},
		},
		{
			name: "date is not YYYY-MM-DD",
			body: map[string]any{"title": "x", "session_date": "12/04/2026", "start_time": "18:00", "end_time": "20:00", "courts": 2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.as(admin).post("/api/admin/sessions", tc.body).expect(http.StatusBadRequest)
		})
	}
}

func TestCreateSession_RequiresAnAuthenticatedCreator(t *testing.T) {
	h := newHarness(t)

	h.as(nil).post("/api/admin/sessions", map[string]any{
		"title": "x", "session_date": sydneyDate(14),
		"start_time": "18:00", "end_time": "20:00", "courts": 2,
	}).expect(http.StatusUnauthorized)
}

func TestUpdateSession_ChangesTitleAndRecalculatesCapacity(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 1)

	newTitle := "Renamed"
	var updated models.Session
	h.as(admin).put("/api/admin/sessions/"+session.ID.String(), map[string]any{
		"title":  newTitle,
		"courts": 3,
	}).expect(http.StatusOK).decode(&updated)

	if updated.Title != newTitle {
		t.Fatalf("expected the title to change, got %q", updated.Title)
	}
	if updated.MaxPlayers != 16 {
		t.Fatalf("expected three courts to seat 16, got %d", updated.MaxPlayers)
	}
}

func TestUpdateSession_RejectsAnInvalidID(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	h.as(admin).put("/api/admin/sessions/not-a-uuid", map[string]any{"courts": 2}).
		expect(http.StatusBadRequest)
}

func TestCancelSession_MarksItCancelledAndKeepsTheReason(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 2)

	h.as(admin).post("/api/admin/sessions/"+session.ID.String()+"/cancel",
		map[string]string{"reason": "Court flooded"}).expect(http.StatusOK)

	var body struct {
		Session models.Session `json:"session"`
	}
	h.as(admin).get("/api/sessions/" + session.ID.String()).expect(http.StatusOK).decode(&body)

	if body.Session.Status != models.SessionStatusCancelled {
		t.Fatalf("expected the session to be cancelled, got %s", body.Session.Status)
	}
	if body.Session.CancellationReason != "Court flooded" {
		t.Fatalf("expected the reason to be kept, got %q", body.Session.CancellationReason)
	}
}

func TestDeleteSession_RemovesIt(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 2)

	h.as(admin).del("/api/admin/sessions/" + session.ID.String()).expect(http.StatusOK)
	h.as(admin).get("/api/sessions/" + session.ID.String()).expect(http.StatusNotFound)
}

func TestDeleteSession_RejectsAnInvalidID(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	h.as(admin).del("/api/admin/sessions/not-a-uuid").expect(http.StatusBadRequest)
}

func TestAddPlayerRSVP_LetsAnAdminRSVPOnSomeoneElsesBehalf(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := makeSession(t, admin.ID, 1)

	h.as(admin).post("/api/admin/sessions/"+session.ID.String()+"/rsvp/"+player.ID.String(),
		map[string]any{"status": "in"}).expect(http.StatusOK)

	var rsvp models.RSVP
	h.as(player).get("/api/sessions/" + session.ID.String() + "/rsvp/me").
		expect(http.StatusOK).decode(&rsvp)

	if rsvp.Status != models.RSVPStatusIn {
		t.Fatalf("expected the player to be marked in, got %s", rsvp.Status)
	}
	if !rsvp.AddedByAdmin {
		t.Fatal("expected the RSVP to be flagged as added by an admin")
	}
}

func TestAddPlayerRSVP_RejectsABadStatus(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := makeSession(t, admin.ID, 1)

	h.as(admin).post("/api/admin/sessions/"+session.ID.String()+"/rsvp/"+player.ID.String(),
		map[string]any{"status": "perhaps"}).expect(http.StatusBadRequest)
}

func TestAddPlayerRSVP_RejectsAUserIDThatIsNotAUUID(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 1)

	h.as(admin).post("/api/admin/sessions/"+session.ID.String()+"/rsvp/not-a-uuid",
		map[string]any{"status": "in"}).expect(http.StatusBadRequest)
}

// --- club -----------------------------------------------------------------

func TestUpdateClub_AppliesOnlyTheFieldsProvided(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	var before models.Club
	if err := database.DB.First(&before).Error; err != nil {
		t.Fatalf("expected the migration to seed a club: %v", err)
	}

	var after models.Club
	h.as(admin).put("/api/admin/club", map[string]any{"venue_name": "New Courts"}).
		expect(http.StatusOK).decode(&after)

	if after.VenueName != "New Courts" {
		t.Fatalf("expected the venue name to change, got %q", after.VenueName)
	}
	// A field that was not in the request body must be left alone.
	if after.Name != before.Name {
		t.Fatalf("expected the club name to be untouched, got %q (was %q)", after.Name, before.Name)
	}
}

func TestClubSessionDisplaySettingsPersistAndCanBeCleared(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	var club models.Club
	h.as(nil).get("/api/club").expect(http.StatusOK).decode(&club)
	if club.TimeFormat != "24h" || club.CourtNumber != 0 {
		t.Fatalf("unexpected display defaults: %+v", club)
	}
	h.as(admin).put("/api/admin/club", map[string]any{"court_number": 8, "time_format": "12h"}).expect(http.StatusOK)
	// Saving another setting must retain both display choices.
	h.as(admin).put("/api/admin/club", map[string]any{"venue_name": "BadmintonWorx Norwest"}).expect(http.StatusOK)
	h.as(nil).get("/api/club").expect(http.StatusOK).decode(&club)
	if club.CourtNumber != 8 || club.TimeFormat != "12h" || club.VenueName != "BadmintonWorx Norwest" {
		t.Fatalf("display settings were not retained: %+v", club)
	}
	h.as(admin).put("/api/admin/club", map[string]any{"court_number": 0, "time_format": "24h"}).expect(http.StatusOK)
	h.as(nil).get("/api/club").expect(http.StatusOK).decode(&club)
	if club.CourtNumber != 0 || club.TimeFormat != "24h" {
		t.Fatalf("could not clear court or restore time format: %+v", club)
	}
}

func TestClubSessionDisplaySettingsRejectInvalidValues(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	for _, body := range []map[string]any{
		{"court_number": -1}, {"court_number": 1000}, {"court_number": 8.5},
		{"time_format": "12"}, {"time_format": ""},
	} {
		h.as(admin).put("/api/admin/club", body).expect(http.StatusBadRequest)
	}
	var club models.Club
	h.as(nil).get("/api/club").expect(http.StatusOK).decode(&club)
	if club.CourtNumber != 0 || club.TimeFormat != "24h" {
		t.Fatalf("invalid request changed settings: %+v", club)
	}
}

func TestCancelSession_RejectsNonAdmins(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 1)
	endpoint := "/api/admin/sessions/" + session.ID.String() + "/cancel"
	h.as(nil).post(endpoint, nil).expect(http.StatusUnauthorized)
	h.as(makePlayer(t)).post(endpoint, nil).expect(http.StatusForbidden)
	pending := makePending(t)
	pending.Role = models.RoleAdmin
	h.as(pending).post(endpoint, nil).expect(http.StatusForbidden)
	var stored models.Session
	if err := database.DB.First(&stored, "id = ?", session.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != models.SessionStatusOpen {
		t.Fatal("unauthorized cancellation changed the session")
	}
	var count int64
	database.DB.Model(&models.Announcement{}).Count(&count)
	if count != 0 {
		t.Fatal("unauthorized request created an announcement")
	}
}

func TestCancelSession_OptionalReasonAndMalformedBody(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 1)
	endpoint := "/api/admin/sessions/" + session.ID.String() + "/cancel"
	for _, body := range []any{map[string]any{"reason": 123}, map[string]any{"reason": strings.Repeat("x", 1001)}} {
		h.as(admin).post(endpoint, body).expect(http.StatusBadRequest)
	}
	h.as(admin)
	request := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"reason":`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON accepted: %d", response.Code)
	}
	h.as(admin).post(endpoint, nil).expect(http.StatusOK)
	h.as(admin).post(endpoint, map[string]string{"reason": "Changed"}).expect(http.StatusOK)
	var notices []models.Notification
	h.as(admin).get("/api/users/me/notifications/history").expect(http.StatusOK).decode(&notices)
	if len(notices) != 1 || !strings.Contains(notices[0].Body, "No reason provided.") || !strings.Contains(notices[0].Body, "No next session is scheduled.") {
		t.Fatalf("unexpected notices: %+v", notices)
	}
}

func TestAddPlayerRSVP_AfterDeadlinePreservesClosureAndMarksLate(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := makeSession(t, admin.ID, 1)
	deadline := utils.NowInSydney().Add(-time.Hour).Truncate(time.Microsecond)
	database.DB.Model(&session).Update("rsvp_deadline", deadline)
	var rsvp models.RSVP
	h.as(admin).post("/api/admin/sessions/"+session.ID.String()+"/rsvp/"+player.ID.String(), map[string]any{"status": "in"}).expect(http.StatusOK).decode(&rsvp)
	if !rsvp.AddedByAdmin || !rsvp.IsLateRSVP || rsvp.Status != models.RSVPStatusIn {
		t.Fatalf("expected late admin RSVP, got %+v", rsvp)
	}
	database.DB.First(&session, "id = ?", session.ID)
	if !session.RSVPDeadline.Equal(deadline) {
		t.Fatal("admin override changed the deadline")
	}
	h.as(player).post("/api/sessions/"+session.ID.String()+"/rsvp", map[string]any{"status": "out"}).expect(http.StatusBadRequest)
}

func TestAddPlayerRSVP_RejectsUnapprovedMembers(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := makeSession(t, admin.ID, 1)
	player := makePending(t)
	h.as(admin).post("/api/admin/sessions/"+session.ID.String()+"/rsvp/"+player.ID.String(), map[string]any{"status": "in"}).expect(http.StatusBadRequest)
	var count int64
	database.DB.Model(&models.RSVP{}).Where("session_id = ?", session.ID).Count(&count)
	if count != 0 {
		t.Fatal("created an RSVP for an unapproved member")
	}
}

func TestClubRSVPDefaultUpdatesFutureSessions(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	future := makeSession(t, admin.ID, 2)
	past := makeSession(t, admin.ID, 2)
	if err := database.DB.Model(&past).UpdateColumn("starts_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	originalPast := past.RSVPDeadline
	custom := utils.NowInSydney().Add(24 * time.Hour).Truncate(time.Second)
	h.as(admin).put("/api/admin/sessions/"+future.ID.String(), map[string]any{"rsvp_deadline": custom.Format(time.RFC3339)}).expect(http.StatusOK)
	h.as(admin).put("/api/admin/club", map[string]any{"rsvp_deadline_hours": 48}).expect(http.StatusOK)
	var saved models.Session
	if err := database.DB.First(&saved, "id = ?", future.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.StartsAt.Sub(saved.RSVPDeadline) != 48*time.Hour {
		t.Fatalf("future custom deadline was not replaced: %v", saved.RSVPDeadline)
	}
	saved = models.Session{}
	if err := database.DB.First(&saved, "id = ?", past.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !saved.RSVPDeadline.Equal(originalPast) {
		t.Fatal("past deadline changed")
	}
	var club map[string]any
	h.as(nil).get("/api/club").expect(http.StatusOK).decode(&club)
	if club["rsvp_deadline_hours"] != float64(48) {
		t.Fatalf("default was not saved: %v", club)
	}
	// Saving the same default must preserve later per-session edits.
	h.as(admin).put("/api/admin/sessions/"+future.ID.String(), map[string]any{"rsvp_deadline": custom.Format(time.RFC3339)}).expect(http.StatusOK)
	h.as(admin).put("/api/admin/club", map[string]any{"rsvp_deadline_hours": 48}).expect(http.StatusOK)
	saved = models.Session{}
	if err := database.DB.First(&saved, "id = ?", future.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !saved.RSVPDeadline.Equal(custom) {
		t.Fatal("unchanged default replaced custom deadline")
	}
	// Zero is a valid default: RSVPs close at the start.
	h.as(admin).put("/api/admin/club", map[string]any{"rsvp_deadline_hours": 0}).expect(http.StatusOK)
	saved = models.Session{}
	if err := database.DB.First(&saved, "id = ?", future.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !saved.RSVPDeadline.Equal(*saved.StartsAt) {
		t.Fatal("zero did not close at start")
	}
}

func TestClubRSVPDefaultRejectsInvalidValuesAndNonAdmins(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	for _, hours := range []any{-1, 8761, 1.5, "48"} {
		h.as(admin).put("/api/admin/club", map[string]any{"rsvp_deadline_hours": hours}).expect(http.StatusBadRequest)
	}
	h.as(makePlayer(t)).put("/api/admin/club", map[string]any{"rsvp_deadline_hours": 48}).expect(http.StatusForbidden)
}

func TestConfiguredRSVPDefaultIsUsedForNewSessions(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	h.as(admin).put("/api/admin/club", map[string]any{"rsvp_deadline_hours": 36}).expect(http.StatusOK)
	var session models.Session
	h.as(admin).post("/api/admin/sessions", map[string]any{"title": "Configured default", "session_date": sydneyDate(14), "start_time": "18:00", "end_time": "20:00", "courts": 1}).expect(http.StatusCreated).decode(&session)
	if session.StartsAt.Sub(session.RSVPDeadline) != 36*time.Hour {
		t.Fatal("new session ignored saved default")
	}
	h.as(admin).put("/api/admin/sessions/"+session.ID.String(), map[string]any{"rsvp_deadline": session.StartsAt.Add(time.Minute).Format(time.RFC3339)}).expect(http.StatusBadRequest)
	h.as(admin).put("/api/admin/club", map[string]any{"venue_name": "New venue"}).expect(http.StatusOK)
	var saved models.Session
	if err := database.DB.First(&saved, "id = ?", session.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !saved.RSVPDeadline.Equal(session.RSVPDeadline) {
		t.Fatal("unrelated setting or invalid edit changed deadline")
	}
}

func TestGuestRSVP_AdminAccessAndSessionRead(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	pending := makePending(t)
	session := makeSession(t, admin.ID, 1)
	url := "/api/admin/sessions/" + session.ID.String() + "/guests"
	body := map[string]any{"guest_name": "Alex", "charged_to_user_id": player.ID, "status": "in"}
	h.as(player).post(url, body).expect(http.StatusForbidden)
	h.as(pending).post(url, body).expect(http.StatusForbidden)
	var guest models.GuestRSVP
	h.as(admin).post(url, body).expect(http.StatusOK).decode(&guest)
	var detail struct {
		Session models.Session `json:"session"`
	}
	h.as(player).get("/api/sessions/" + session.ID.String()).expect(http.StatusOK).decode(&detail)
	if len(detail.Session.GuestRSVPs) != 1 || detail.Session.GuestRSVPs[0].GuestName != "Alex" {
		t.Fatalf("guest not visible: %+v", detail)
	}
	body["status"] = "out"
	body["guest_name"] = "Alex Smith"
	h.as(player).put(url+"/"+guest.ID.String(), body).expect(http.StatusForbidden)
	h.as(admin).put(url+"/"+guest.ID.String(), body).expect(http.StatusOK).decode(&guest)
	if guest.Status != models.RSVPStatusOut || guest.GuestName != "Alex Smith" {
		t.Fatalf("guest not updated: %+v", guest)
	}
	for _, invalid := range []map[string]any{
		{"guest_name": "Alex", "status": "in"},
		{"guest_name": " ", "charged_to_user_id": player.ID, "status": "in"},
		{"guest_name": "Alex", "charged_to_user_id": player.ID, "status": "maybe"},
		{"guest_name": "Alex", "charged_to_user_id": pending.ID, "status": "in"},
	} {
		h.as(admin).post(url, invalid).expect(http.StatusBadRequest)
	}
	h.as(admin).put(url+"/bad-id", body).expect(http.StatusBadRequest)
	h.as(admin).post("/api/admin/sessions/bad-id/guests", body).expect(http.StatusBadRequest)
}

func TestDeleteGuestRSVPAdminOnly(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	pending := makePending(t)
	session := makeSession(t, admin.ID, 1)
	url := "/api/admin/sessions/" + session.ID.String() + "/guests"
	var guest models.GuestRSVP
	h.as(admin).post(url, map[string]any{"guest_name": "Rondo", "charged_to_user_id": player.ID, "status": "in"}).expect(http.StatusOK).decode(&guest)
	target := url + "/" + guest.ID.String()
	h.as(player).del(target).expect(http.StatusForbidden)
	h.as(pending).del(target).expect(http.StatusForbidden)
	h.as(nil).del(target).expect(http.StatusUnauthorized)
	h.as(admin).del(url + "/bad-id").expect(http.StatusBadRequest)
	h.as(admin).del("/api/admin/sessions/bad-id/guests/" + guest.ID.String()).expect(http.StatusBadRequest)
	h.as(admin).del(target).expect(http.StatusNoContent)
	var detail struct {
		Session models.Session `json:"session"`
	}
	h.as(player).get("/api/sessions/" + session.ID.String()).expect(http.StatusOK).decode(&detail)
	if len(detail.Session.GuestRSVPs) != 0 {
		t.Fatal("removed guest remains visible")
	}
	h.as(admin).del(target).expect(http.StatusBadRequest)
}
