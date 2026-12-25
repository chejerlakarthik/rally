package services

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
)

func TestCancelUnplayedRetainsAttendanceWithoutSideEffects(t *testing.T) {
	f, service, in := expenseFixture(t)
	rsvp := models.RSVP{SessionID: f.session.ID, UserID: in.ParticipantIDs[0], Status: models.RSVPStatusIn}
	if err := database.DB.Create(&rsvp).Error; err != nil {
		t.Fatal(err)
	}
	guest := models.GuestRSVP{SessionID: f.session.ID, GuestName: "Guest", ChargedToUserID: in.ParticipantIDs[0], Status: models.RSVPStatusIn}
	if err := database.DB.Create(&guest).Error; err != nil {
		t.Fatal(err)
	}
	var entriesBefore int64
	database.DB.Model(&models.LedgerEntry{}).Count(&entriesBefore)
	result, err := service.CancelUnplayedSession(f.session.ID, "  Court unavailable  ", &f.admin)
	if err != nil || result.Status != models.SessionStatusCancelled || result.CancellationReason != "Court unavailable" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	// Retry must not replace the original explanation.
	if retry, err := service.CancelUnplayedSession(f.session.ID, "different reason", &f.admin); err != nil || retry.CancellationReason != result.CancellationReason {
		t.Fatalf("retry=%+v err=%v", retry, err)
	}
	for _, tc := range []struct {
		model any
		want  int64
	}{
		{&models.RSVP{}, 1}, {&models.GuestRSVP{}, 1}, {&models.LedgerEntry{}, entriesBefore},
		{&models.Settlement{}, 0}, {&models.ChargeLine{}, 0}, {&models.Announcement{}, 0},
		{&models.Notification{}, 0}, {&models.NotificationOutbox{}, 0},
	} {
		var got int64
		if err := database.DB.Model(tc.model).Count(&got).Error; err != nil || got != tc.want {
			t.Fatalf("%T count=%d want=%d err=%v", tc.model, got, tc.want, err)
		}
	}
	items, err := service.ListUnsettledSessions()
	if err != nil || len(items) != 0 {
		t.Fatalf("pending=%+v err=%v", items, err)
	}
	history, _, err := f.settlement.ListPastSessions(50, 0, PlayDateRange{})
	if err != nil || len(history) != 1 || history[0].Status != models.SessionStatusCancelled || history[0].Settled {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	if _, err := service.Preview(f.session.ID, in, &f.admin); err == nil {
		t.Fatal("cancelled session can be expensed")
	}
	assertBalanced(t)
}

func TestCancelUnplayedPermissionsAndValidation(t *testing.T) {
	f, service, _ := expenseFixture(t)
	player := newUser(t, "player")
	pendingAdmin := f.admin
	pendingAdmin.MembershipStatus = models.MembershipPending
	for _, actor := range []*models.User{nil, &player, &pendingAdmin} {
		if _, err := service.CancelUnplayedSession(f.session.ID, "", actor); err == nil {
			t.Fatal("unauthorized cancellation")
		}
	}
	if _, err := service.CancelUnplayedSession(f.session.ID, strings.Repeat("界", 1001), &f.admin); err == nil {
		t.Fatal("oversized reason accepted")
	}
	if _, err := service.CancelUnplayedSession(uuid.New(), "", &f.admin); err == nil {
		t.Fatal("unknown session accepted")
	}
	for _, day := range []int{0, 1} {
		session := newSession(t, f.sessions, f.admin.ID, 1)
		// Exact instants let this exercise an ongoing and a future session at any time of day.
		start, end := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		if day == 1 {
			start = time.Now().Add(time.Hour)
			end = start.Add(time.Hour)
		}
		if err := database.DB.Model(session).UpdateColumns(map[string]any{"starts_at": start, "ends_at": end}).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := service.CancelUnplayedSession(session.ID, "", &f.admin); err == nil {
			t.Fatal("ongoing/future session accepted")
		}
	}
	result, err := service.CancelUnplayedSession(f.session.ID, "", &f.admin)
	if err != nil || result.CancellationReason != "" {
		t.Fatalf("optional reason rejected: %v", err)
	}
}

func TestCancelUnplayedRejectsImportedSession(t *testing.T) {
	settlement, user := importedHistoryFixture(t)
	user.Role = models.RoleAdmin
	session := historicalSchedule(t, user.ID, "2024-04-02", "20:00")
	if _, err := NewExpenseService(settlement, settlement.ledger).CancelUnplayedSession(session.ID, "", &user); err == nil {
		t.Fatal("imported schedule cancelled")
	}
}

func TestCancelUnplayedRejectsSettlementHistory(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "reversed"}[reverse], func(t *testing.T) {
			f, service, in := expenseFixture(t)
			preview, err := service.Preview(f.session.ID, in, &f.admin)
			if err != nil {
				t.Fatal(err)
			}
			in = preview.Input
			in.ExpectedPreview = preview.Fingerprint
			record, err := service.Confirm(f.session.ID, in, &f.admin)
			if err != nil {
				t.Fatal(err)
			}
			if reverse {
				if _, err := f.settlement.ReverseSettlement(record.ID, "Correction", f.admin.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := service.CancelUnplayedSession(f.session.ID, "", &f.admin); err == nil {
				t.Fatal("session with settlement history cancelled")
			}
		})
	}
}

func TestCancelUnplayedRejectsGameHistory(t *testing.T) {
	for _, void := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "voided"}[void], func(t *testing.T) {
			games, session, players, input := gameFixture(t)
			players[0].Role = models.RoleAdmin
			game, err := games.Create(context.Background(), session.ID, input, players[0])
			if err != nil {
				t.Fatal(err)
			}
			if void {
				if _, err := games.Void(context.Background(), game.ID, game.Version, players[0]); err != nil {
					t.Fatal(err)
				}
			}
			ledger := NewLedgerService()
			if _, err := NewExpenseService(NewSettlementService(ledger), ledger).CancelUnplayedSession(session.ID, "", players[0]); err == nil {
				t.Fatal("session with game history cancelled")
			}
		})
	}
}

func TestCancelUnplayedSerializesWithSettlement(t *testing.T) {
	f, service, in := expenseFixture(t)
	p, err := service.Preview(f.session.ID, in, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	in = p.Input
	in.ExpectedPreview = p.Fingerprint
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; _, err := service.CancelUnplayedSession(f.session.ID, "", &f.admin); results <- err }()
	go func() { <-start; _, err := service.Confirm(f.session.ID, in, &f.admin); results <- err }()
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("exactly one operation must succeed: %v / %v", a, b)
	}
	var session models.Session
	database.DB.First(&session, "id = ?", f.session.ID)
	var settlements int64
	database.DB.Model(&models.Settlement{}).Where("session_id = ?", session.ID).Count(&settlements)
	if (session.Status == models.SessionStatusCancelled) != (settlements == 0) {
		t.Fatal("cancelled and settled states overlap")
	}
	assertBalanced(t)
}

func TestCancelUnplayedSerializesWithGameCreation(t *testing.T) {
	games, session, players, in := gameFixture(t)
	players[0].Role = models.RoleAdmin
	ledger := NewLedgerService()
	service := NewExpenseService(NewSettlementService(ledger), ledger)
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; _, err := service.CancelUnplayedSession(session.ID, "", players[0]); results <- err }()
	go func() {
		<-start
		_, err := games.Create(context.Background(), session.ID, in, players[0])
		results <- err
	}()
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("exactly one operation must succeed: %v / %v", a, b)
	}
}
