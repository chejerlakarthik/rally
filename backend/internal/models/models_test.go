package models

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMaxPlayersForCourts(t *testing.T) {
	tests := []struct {
		courts int
		want   int
	}{
		{courts: 1, want: 6},
		{courts: 2, want: 10},
		{courts: 3, want: 16},
		{courts: 4, want: 6}, // fallback
		{courts: 0, want: 6}, // fallback
	}

	for _, tt := range tests {
		if got := MaxPlayersForCourts(tt.courts); got != tt.want {
			t.Errorf("MaxPlayersForCourts(%d) = %d, want %d", tt.courts, got, tt.want)
		}
	}
}

func TestSession_IsRSVPOpen(t *testing.T) {
	futureSession := Session{
		RSVPDeadline: time.Now().Add(24 * time.Hour),
	}
	if !futureSession.IsRSVPOpen() {
		t.Error("expected IsRSVPOpen to be true for future deadline")
	}

	pastSession := Session{
		RSVPDeadline: time.Now().Add(-1 * time.Hour),
	}
	if pastSession.IsRSVPOpen() {
		t.Error("expected IsRSVPOpen to be false for past deadline")
	}
}

func TestUser_IsApprovedAndIsAdmin(t *testing.T) {
	pendingUser := User{
		Role:             RolePending,
		MembershipStatus: MembershipPending,
	}
	if pendingUser.IsApproved() {
		t.Error("pending user should not be approved")
	}
	if pendingUser.IsAdmin() {
		t.Error("pending user should not be admin")
	}

	playerUser := User{
		Role:             RolePlayer,
		MembershipStatus: MembershipApproved,
	}
	if !playerUser.IsApproved() {
		t.Error("player with approved status should be approved")
	}
	if playerUser.IsAdmin() {
		t.Error("player should not be admin")
	}

	adminUser := User{
		Role:             RoleAdmin,
		MembershipStatus: MembershipApproved,
	}
	if !adminUser.IsApproved() {
		t.Error("admin with approved status should be approved")
	}
	if !adminUser.IsAdmin() {
		t.Error("admin role user should be admin")
	}
}

func TestUserNotificationPreferences_Toggles(t *testing.T) {
	prefs := UserNotificationPreferences{
		PushEnabled:            true,
		PushSessionReminders:   true,
		PushRSVPDeadlines:      false,
		PushWaitlistUpdates:    true,
		PushAdminAnnouncements: false,
	}

	// Push checks
	if !prefs.IsPushEnabledForType(NotificationSessionReminder) {
		t.Error("push session reminders should be enabled")
	}
	if prefs.IsPushEnabledForType(NotificationRSVPDeadline) {
		t.Error("push rsvp deadlines should be disabled")
	}
	if !prefs.IsPushEnabledForType(NotificationWaitlistUpdate) {
		t.Error("push waitlist updates should be enabled")
	}
	if prefs.IsPushEnabledForType(NotificationAdminAnnouncement) {
		t.Error("push admin announcements should be disabled")
	}

	// Master switches
	prefs.PushEnabled = false
	if prefs.IsPushEnabledForType(NotificationSessionReminder) {
		t.Error("when PushEnabled is false, all push types should return false")
	}

	// Unknown type
	if prefs.IsPushEnabledForType("unknown_type") {
		t.Error("unknown type should return false")
	}
}

func TestModelBeforeCreateHooks(t *testing.T) {
	user := &User{}
	_ = user.BeforeCreate(nil)
	if user.ID == uuid.Nil {
		t.Error("expected user ID to be initialized")
	}

	session := &Session{Courts: 2}
	_ = session.BeforeCreate(nil)
	if session.ID == uuid.Nil {
		t.Error("expected session ID to be initialized")
	}
	if session.MaxPlayers != 10 {
		t.Errorf("expected session max players to be 10, got %d", session.MaxPlayers)
	}

	pref := &UserNotificationPreferences{}
	_ = pref.BeforeCreate(nil)
	if pref.ID == uuid.Nil {
		t.Error("expected pref ID to be initialized")
	}

	pushToken := &UserPushToken{}
	_ = pushToken.BeforeCreate(nil)
	if pushToken.ID == uuid.Nil {
		t.Error("expected push token ID to be initialized")
	}
	if pushToken.LastUsedAt.IsZero() {
		t.Error("expected push token LastUsedAt to be set")
	}

	notif := &Notification{}
	_ = notif.BeforeCreate(nil)
	if notif.ID == uuid.Nil {
		t.Error("expected notification ID to be initialized")
	}

	rsvp := &RSVP{}
	_ = rsvp.BeforeCreate(nil)
	if rsvp.ID == uuid.Nil {
		t.Error("expected rsvp ID to be initialized")
	}
	if rsvp.RSVPTimestamp.IsZero() {
		t.Error("expected rsvp timestamp to be stamped, since waitlist order depends on it")
	}

	// An explicit timestamp is the arrival order the waitlist sorts on, so the
	// hook must not overwrite one that was set deliberately.
	arrived := time.Now().Add(-time.Hour)
	backdated := &RSVP{RSVPTimestamp: arrived}
	_ = backdated.BeforeCreate(nil)
	if !backdated.RSVPTimestamp.Equal(arrived) {
		t.Errorf("expected an explicit rsvp timestamp to be preserved, got %s", backdated.RSVPTimestamp)
	}

	club := &Club{}
	_ = club.BeforeCreate(nil)
	if club.ID == uuid.Nil {
		t.Error("expected club ID to be initialized")
	}

	announcement := &Announcement{}
	_ = announcement.BeforeCreate(nil)
	if announcement.ID == uuid.Nil {
		t.Error("expected announcement ID to be initialized")
	}
	if announcement.SentAt.IsZero() {
		t.Error("expected announcement SentAt to be set")
	}
}

// KAR-15: a User must not be able to encode its contact data or its
// identity-provider subject, however it reaches a response.
func TestUserJSON_IsThePublicShapeOnly(t *testing.T) {
	user := User{
		ID: uuid.New(), Auth0ID: "auth0|subject", Email: "jo@example.com", PhoneNumber: "+61400000000",
		Name: "Jo Bloggs", Nickname: "JB", ProfilePicture: "https://example.com/jo.png",
		Role: RoleAdmin, MembershipStatus: MembershipApproved,
	}
	type wrapper struct {
		Direct  User       `json:"direct"`
		Pointer *User      `json:"pointer"`
		List    []User     `json:"list"`
		Nested  *RSVP      `json:"nested"`
		Guest   *GuestRSVP `json:"guest"`
	}
	raw, err := json.Marshal(wrapper{
		Direct: user, Pointer: &user, List: []User{user},
		Nested: &RSVP{User: &user}, Guest: &GuestRSVP{ChargedToUser: &user},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"auth0|subject", "jo@example.com", "+61400000000", `"email"`, `"phone_number"`, `"auth0_id"`, `"role"`, `"membership_status"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("encoded user contains %s: %s", forbidden, raw)
		}
	}

	var direct map[string]any
	single, _ := json.Marshal(user)
	if err := json.Unmarshal(single, &direct); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id": user.ID.String(), "name": "Jo Bloggs", "nickname": "JB", "display_name": "JB",
		"profile_picture": "https://example.com/jo.png",
	}
	if !reflect.DeepEqual(direct, want) {
		t.Errorf("public shape = %v, want %v", direct, want)
	}

	// A type alias is the usual way to sidestep MarshalJSON; the struct tags
	// alone must still hold the line.
	type plain User
	aliased, _ := json.Marshal(plain(user))
	for _, forbidden := range []string{"auth0|subject", "jo@example.com", "+61400000000"} {
		if strings.Contains(string(aliased), forbidden) {
			t.Errorf("struct tags alone expose %s: %s", forbidden, aliased)
		}
	}
}

func TestUserDetail_CarriesContactDataButNeverTheSubject(t *testing.T) {
	signedIn := User{Auth0ID: "auth0|subject", Email: "jo@example.com", PhoneNumber: "+61400000000", Name: "Jo Bloggs"}
	raw, _ := json.Marshal(signedIn.Detail())
	for _, wanted := range []string{`"email":"jo@example.com"`, `"phone_number":"+61400000000"`, `"has_signed_in":true`, `"display_name":"Jo"`} {
		if !strings.Contains(string(raw), wanted) {
			t.Errorf("detail is missing %s: %s", wanted, raw)
		}
	}
	if strings.Contains(string(raw), "auth0") {
		t.Errorf("detail exposes the identity subject: %s", raw)
	}
	invited := User{Auth0ID: NewInvitePlaceholder(), Email: "new@example.com", Name: "New Member"}
	if invited.Detail().HasSignedIn {
		t.Error("an unclaimed invite reports has_signed_in")
	}
}

func TestPublicDisplayName_NeverFallsBackToAnAddress(t *testing.T) {
	nameless := User{Email: "nameless@example.com"}
	if got := nameless.Public().DisplayName; got != FallbackDisplayName {
		t.Errorf("display name = %q, want %q", got, FallbackDisplayName)
	}
	for in, want := range map[string]string{
		"jo.bloggs@example.com": "jo.bloggs", " Jo Bloggs ": "Jo Bloggs", "": "", "@example.com": "",
	} {
		if got := NameFromProfile(in); got != want {
			t.Errorf("NameFromProfile(%q) = %q, want %q", in, got, want)
		}
	}
}

// The auth0_id key survives on admin member management for old clients only,
// and must never carry the subject.
func TestAdminDetail_LegacyAuth0IDIsAPlaceholderNeverTheSubject(t *testing.T) {
	signedIn := User{Auth0ID: "google-oauth2|12345", Name: "Jo Bloggs"}
	raw, _ := json.Marshal(signedIn.AdminDetail())
	if !strings.Contains(string(raw), `"auth0_id":""`) || strings.Contains(string(raw), "12345") {
		t.Errorf("signed-in member: %s", raw)
	}
	invited := User{Auth0ID: NewInvitePlaceholder(), Name: "New Member"}
	raw, _ = json.Marshal(invited.AdminDetail())
	if !strings.Contains(string(raw), `"auth0_id":"invite:pending"`) || strings.Contains(string(raw), invited.Auth0ID) {
		t.Errorf("invited member: %s", raw)
	}
	// What the old frontend does with it: auth0_id.startsWith("invite:").
	if !strings.HasPrefix(LegacyInvitePlaceholder, InvitePlaceholderPrefix) {
		t.Error("the placeholder no longer reads as an unclaimed invite to old clients")
	}
	for _, wanted := range []string{`"email"`, `"has_signed_in":false`, `"membership_status"`} {
		if !strings.Contains(string(raw), wanted) {
			t.Errorf("admin detail lost %s: %s", wanted, raw)
		}
	}
}

func TestRoster_AddsApprovedStatusWithoutChangingTheNestedShape(t *testing.T) {
	user := User{ID: uuid.New(), Name: "Jo Bloggs", Email: "jo@example.com", MembershipStatus: MembershipApproved}
	raw, _ := json.Marshal(Roster([]User{user}))
	if !strings.Contains(string(raw), `"membership_status":"approved"`) || strings.Contains(string(raw), "jo@example.com") {
		t.Errorf("roster row: %s", raw)
	}
	nested, _ := json.Marshal(RSVP{User: &user})
	if strings.Contains(string(nested), "membership_status") {
		t.Errorf("a nested member carries membership_status: %s", nested)
	}
}

func TestWithoutAddress_CutsAtTheFirstAtSign(t *testing.T) {
	for in, want := range map[string]string{
		"first.last@x.com":   "first.last",
		"Sam @ Work":         "Sam",
		"@handle":            "",
		"":                   "",
		"  Jo Bloggs  ":      "Jo Bloggs",
		"José Álvarez":       "José Álvarez",
		"李小龍":                "李小龍",
		"josé@example.com":   "josé",
		"a@b@c.com":          "a",
		"Zoë\u00a0@ example": "Zoë",
	} {
		if got := WithoutAddress(in); got != want {
			t.Errorf("WithoutAddress(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(WithoutAddress(in), "@") {
			t.Errorf("WithoutAddress(%q) still holds an @", in)
		}
		if HasAddress(in) != strings.Contains(in, "@") {
			t.Errorf("HasAddress(%q) is wrong", in)
		}
	}
}

// Read side, whatever the row holds: no public form of a member carries an
// address, and the admin detail still shows what is stored.
func TestPublicForms_NeverEmitAnAddressStoredAsAName(t *testing.T) {
	for _, tc := range []struct {
		name, nickname                      string
		wantName, wantNickname, wantDisplay string
	}{
		{"first.last@x.com", "", "first.last", "", "first.last"},
		{"Jo Bloggs", "jo@x.com", "Jo Bloggs", "jo", "jo"},
		{"Jo Bloggs", "@handle", "Jo Bloggs", "", "Jo"},
		{"@handle", "", "", "", FallbackDisplayName},
		{"Sam Lee @ Work", "", "Sam Lee", "", "Sam"},
		{"José Álvarez", "", "José Álvarez", "", "José"},
	} {
		user := User{Name: tc.name, Nickname: tc.nickname}
		public := user.Public()
		if public.Name != tc.wantName || public.Nickname != tc.wantNickname || public.DisplayName != tc.wantDisplay {
			t.Errorf("%q/%q: public = %+v", tc.name, tc.nickname, public)
		}
		raw, _ := json.Marshal(user)
		if strings.Contains(string(raw), "@") {
			t.Errorf("%q/%q: encoded member holds an @: %s", tc.name, tc.nickname, raw)
		}
		if strings.Contains(user.DisplayName(), "@") || strings.Contains(user.PublicName(), "@") {
			t.Errorf("%q/%q: DisplayName or PublicName holds an @", tc.name, tc.nickname)
		}
		if detail := user.Detail(); detail.Name != tc.name || detail.Nickname != tc.nickname {
			t.Errorf("%q/%q: the admin detail must show the stored values, got %+v", tc.name, tc.nickname, detail)
		}
	}
}
