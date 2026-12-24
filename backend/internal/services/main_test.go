package services

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/testsupport"
	"gorm.io/gorm"
)

// These tests exercise real SQL — transaction boundaries and row locks are the whole
// point of the capacity logic, so an in-memory fake would not prove anything. See
// package testsupport for how to point them at a scratch database.

func TestMain(m *testing.M) {
	testsupport.Setup("services_test")
	os.Exit(m.Run())
}

// requireDB skips the test when no scratch database is configured, and otherwise
// hands it an empty schema.
func requireDB(t *testing.T) {
	t.Helper()
	testsupport.RequireDB(t)
}

// recordingNotifier captures notification side effects from services under test.
type recordingNotifier struct {
	mu   sync.Mutex
	sent []sentNotification
}

type sentNotification struct {
	UserID uuid.UUID
	Type   models.NotificationType
	Title  string
}

func (n *recordingNotifier) notifiedUsers() []uuid.UUID {
	n.mu.Lock()
	defer n.mu.Unlock()

	ids := make([]uuid.UUID, 0, len(n.sent))
	for _, s := range n.sent {
		ids = append(ids, s.UserID)
	}
	return ids
}

func (n *recordingNotifier) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = nil
}

// newTestServices returns RSVP/session services and a recorder for unrelated alerts.
func newTestServices(t *testing.T) (*RSVPService, *SessionService, *recordingNotifier) {
	t.Helper()
	requireDB(t)

	notifier := &recordingNotifier{}
	return NewRSVPService(), NewSessionService(), notifier
}

// newUser creates an approved player.
func newUser(t *testing.T, label string) models.User {
	t.Helper()

	id := uuid.NewString()
	user := models.User{
		Auth0ID:          "auth0|" + label + "-" + id,
		Email:            label + "-" + id + "@example.com",
		Name:             label,
		Role:             models.RolePlayer,
		MembershipStatus: models.MembershipApproved,
	}
	if err := database.DB.Create(&user).Error; err != nil {
		t.Fatalf("failed to create user %s: %v", label, err)
	}
	return user
}

// newUsers creates n approved players.
func newUsers(t *testing.T, n int) []models.User {
	t.Helper()

	users := make([]models.User, 0, n)
	for i := 0; i < n; i++ {
		users = append(users, newUser(t, fmt.Sprintf("player%02d", i)))
	}
	return users
}

// newSession creates an open session far enough ahead that the RSVP deadline is future.
func newSession(t *testing.T, ss *SessionService, creator uuid.UUID, courts int) *models.Session {
	t.Helper()

	session, err := ss.CreateSession(CreateSessionInput{
		Title:       "Test Session",
		SessionDate: time.Now().AddDate(0, 0, 10),
		StartTime:   "18:00",
		EndTime:     "20:00",
		Courts:      courts,
		CreatedBy:   creator,
	})
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}
	return session
}

// rsvpIn is the common case: a player says they are coming.
func rsvpIn(t *testing.T, rs *RSVPService, sessionID, userID uuid.UUID) *models.RSVP {
	t.Helper()

	rsvp, err := rs.CreateOrUpdateRSVP(RSVPInput{
		SessionID: sessionID,
		UserID:    userID,
		Status:    models.RSVPStatusIn,
	}, false)
	if err != nil {
		t.Fatalf("rsvp failed: %v", err)
	}
	return rsvp
}

// statusOf reads a player's stored RSVP.
func statusOf(t *testing.T, rs *RSVPService, sessionID, userID uuid.UUID) *models.RSVP {
	t.Helper()

	rsvp, err := rs.GetUserRSVPForSession(sessionID, userID)
	if err != nil {
		t.Fatalf("failed to read rsvp: %v", err)
	}
	return rsvp
}

// summaryOf reads the session's RSVP counts.
func summaryOf(t *testing.T, rs *RSVPService, sessionID uuid.UUID) *RSVPSummary {
	t.Helper()

	summary, err := rs.GetRSVPSummary(sessionID)
	if err != nil {
		t.Fatalf("failed to read summary: %v", err)
	}
	return summary
}

func (n *recordingNotifier) QueueNotificationWithin(tx *gorm.DB, notification *models.Notification, key string, due, expires time.Time) (*models.NotificationOutbox, error) {
	outbox, err := QueueNotificationWithin(tx, notification, key, due, expires)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, sentNotification{UserID: notification.UserID, Type: notification.NotificationType, Title: notification.Title})
	return outbox, nil
}
