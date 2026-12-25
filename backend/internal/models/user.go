package models

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type UserRole string

const (
	RolePending UserRole = "pending"
	RolePlayer  UserRole = "player"
	RoleAdmin   UserRole = "admin"
)

type MembershipStatus string

const (
	MembershipPending  MembershipStatus = "pending"
	MembershipApproved MembershipStatus = "approved"
	MembershipRejected MembershipStatus = "rejected"
	// MembershipRemoved is a member an admin has taken out of the club. The row
	// stays: RSVPs, ledger entries and settlements reference it, and the ledger
	// is append-only, so deleting a member would tear a hole in the history that
	// the club-position identity is checked against.
	MembershipRemoved MembershipStatus = "removed"
)

// InvitePlaceholderPrefix marks a user row an admin created before the member
// had ever signed in.
//
// auth0_id is unique and not null, so an invited row cannot simply leave it
// empty — the second invite would collide with the first. Auth0 subjects are
// always "<connection>|<subject>", so a colon-separated prefix can never be
// mistaken for one, and giving each invite its own UUID keeps any number of them
// outstanding at once.
const InvitePlaceholderPrefix = "invite:"

// NewInvitePlaceholder mints an auth0_id for a member who has not signed in yet.
func NewInvitePlaceholder() string {
	return InvitePlaceholderPrefix + uuid.NewString()
}

// User is the stored member row.
//
// Its JSON form is the public one: what any approved member may see of another.
// Contact data and the identity-provider subject are tagged `json:"-"` and
// MarshalJSON emits PublicMember, so a User that reaches a response by any
// route (a new handler, a new Preload, a struct that nests one) is safe without
// anyone remembering to convert it. The routes that are permitted more say so
// by returning Detail() instead: the caller's own record and admin member
// management.
//
// Do not embed User in a response struct. The embedded MarshalJSON is promoted
// and would replace the outer struct's encoding.
type User struct {
	ID               uuid.UUID        `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	Auth0ID          string           `gorm:"size:255;uniqueIndex;not null" json:"-"`
	Email            string           `gorm:"size:255;uniqueIndex;not null" json:"-"`
	Name             string           `gorm:"size:255;not null" json:"name"`
	Nickname         string           `gorm:"size:100" json:"nickname"`
	ProfilePicture   string           `gorm:"type:text" json:"profile_picture"`
	PhoneNumber      string           `gorm:"size:50" json:"-"`
	Role             UserRole         `gorm:"size:50;not null;default:'pending'" json:"-"`
	IsPlayer         bool             `gorm:"default:true" json:"-"`
	MembershipStatus MembershipStatus `gorm:"size:50;default:'pending'" json:"-"`
	CreatedAt        time.Time        `json:"-"`
	UpdatedAt        time.Time        `json:"-"`
}

// PublicMember is what one approved member may see of another: enough to name
// them and draw their avatar, and nothing that reaches them outside the club.
type PublicMember struct {
	ID uuid.UUID `json:"id"`
	// Name is the full name. Score entry uses it to tell apart two members who
	// share a first name.
	Name     string `json:"name"`
	Nickname string `json:"nickname"`
	// DisplayName is computed here so a screen never has to derive one, and
	// never has a reason to reach for another field when a name is missing.
	DisplayName    string `json:"display_name"`
	ProfilePicture string `json:"profile_picture"`
}

// MemberDetail is the full member record, contact data included. Only two kinds
// of route may return it: the caller's own record, and admin member management.
// The identity-provider subject is not in it; HasSignedIn carries the one fact
// a screen needs from it.
type MemberDetail struct {
	ID               uuid.UUID        `json:"id"`
	Email            string           `json:"email"`
	Name             string           `json:"name"`
	Nickname         string           `json:"nickname"`
	DisplayName      string           `json:"display_name"`
	ProfilePicture   string           `json:"profile_picture"`
	PhoneNumber      string           `json:"phone_number"`
	Role             UserRole         `json:"role"`
	IsPlayer         bool             `json:"is_player"`
	MembershipStatus MembershipStatus `json:"membership_status"`
	HasSignedIn      bool             `json:"has_signed_in"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
}

// FallbackDisplayName stands in for a member who has neither a nickname nor a
// name, so no screen is tempted to show an email address instead.
const FallbackDisplayName = "Member"

// Public is the form of this member that other approved members may see.
func (u User) Public() PublicMember {
	display := u.DisplayName()
	if display == "" {
		display = FallbackDisplayName
	}
	return PublicMember{
		ID: u.ID, Name: u.PublicName(), Nickname: WithoutAddress(u.Nickname), DisplayName: display, ProfilePicture: u.ProfilePicture,
	}
}

// Detail is the full record, for the member themselves and for admins.
func (u User) Detail() MemberDetail {
	public := u.Public()
	return MemberDetail{
		ID: u.ID, Email: u.Email, Name: u.Name, Nickname: u.Nickname, DisplayName: public.DisplayName,
		ProfilePicture: u.ProfilePicture, PhoneNumber: u.PhoneNumber, Role: u.Role, IsPlayer: u.IsPlayer,
		MembershipStatus: u.MembershipStatus, HasSignedIn: u.HasSignedIn(),
		CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
}

// LegacyInvitePlaceholder is the fixed value AdminMemberDetail sends as
// auth0_id for a member who has not signed in. It identifies nobody.
const LegacyInvitePlaceholder = InvitePlaceholderPrefix + "pending"

// AdminMemberDetail is MemberDetail as admin member management returns it.
//
// COMPATIBILITY SHIM, for clients older than the KAR-15 release only. That
// frontend decides "has not signed in" with auth0_id.startsWith("invite:") and
// throws when the key is missing, which blanks the admin members page. So the
// key stays, but it never carries the real subject: it is LegacyInvitePlaceholder
// for an unclaimed invite and empty otherwise. Current clients read
// has_signed_in. Remove LegacyAuth0ID, and this type with it, once the frontend
// from the KAR-15 change has been live for a release.
type AdminMemberDetail struct {
	MemberDetail
	LegacyAuth0ID string `json:"auth0_id"`
}

// AdminDetail is the full record for admin member management.
func (u User) AdminDetail() AdminMemberDetail {
	detail := AdminMemberDetail{MemberDetail: u.Detail()}
	if !detail.HasSignedIn {
		detail.LegacyAuth0ID = LegacyInvitePlaceholder
	}
	return detail
}

// AdminDetails converts a list for an admin roster.
func AdminDetails(users []User) []AdminMemberDetail {
	out := make([]AdminMemberDetail, len(users))
	for i, user := range users {
		out[i] = user.AdminDetail()
	}
	return out
}

// RosterMember is one row of the approved-member roster (GET /api/users).
//
// COMPATIBILITY SHIM, for clients older than the KAR-15 release only. That
// frontend filters the roster with membership_status === "approved" and shows
// an empty player list without it. The roster holds approved members only, so
// the value is constant and says nothing new. It is on this route alone, never
// on the public encoding of a nested member. Remove MembershipStatus, and this
// type with it, once the frontend from the KAR-15 change has been live for a
// release.
type RosterMember struct {
	PublicMember
	MembershipStatus MembershipStatus `json:"membership_status"`
}

// Roster converts approved members for GET /api/users.
func Roster(approved []User) []RosterMember {
	out := make([]RosterMember, len(approved))
	for i, user := range approved {
		out[i] = RosterMember{PublicMember: user.Public(), MembershipStatus: MembershipApproved}
	}
	return out
}

// MarshalJSON makes the public form the only one a User can encode to.
func (u User) MarshalJSON() ([]byte, error) {
	return json.Marshal(u.Public())
}

// WithoutAddress is the one rule for keeping an email address out of a name:
// everything from the first "@" on is dropped, and the rest is trimmed. So
// "first.last@x.com" becomes "first.last", "Sam @ Work" becomes "Sam", and
// "@handle" becomes empty. A value with no "@" is only trimmed.
//
// Names and nicknames are shown to every member, so this is applied wherever
// one is read for display, whatever the stored value is. The SQL form of the
// same rule is services.displayNameSQL.
func WithoutAddress(value string) string {
	local, _, _ := strings.Cut(value, "@")
	return strings.TrimSpace(local)
}

// HasAddress reports whether a name or nickname a person typed would be cut by
// WithoutAddress. Typed values are refused, not rewritten.
func HasAddress(value string) bool {
	return strings.Contains(value, "@")
}

// NameFromProfile cleans a name an identity provider supplied. Providers send
// the email address as the name when they have no other. The result can be
// empty ("@handle"): callers then keep the name they have, or store none and
// let the display name fall back to FallbackDisplayName.
func NameFromProfile(name string) string {
	return WithoutAddress(name)
}

func (u *User) BeforeCreate(tx *gorm.DB) error {
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	return nil
}

func (u *User) IsApproved() bool {
	return u.MembershipStatus == MembershipApproved
}

func (u *User) IsAdmin() bool {
	return u.Role == RoleAdmin
}

// HasSignedIn reports whether this row is bound to a real Auth0 identity yet.
// An invited member who has never logged in has not, which is what makes their
// email still safe for an admin to correct.
func (u *User) HasSignedIn() bool {
	return !strings.HasPrefix(u.Auth0ID, InvitePlaceholderPrefix)
}

// DisplayName is what the club calls this member: their nickname when they have
// chosen one, otherwise their first name.
//
// The first name is the default rather than the full name because that is what
// people are called courtside, and because a member list of full legal names
// reads like a database export. Deriving it here instead of storing it at
// registration means it follows a name change and there is no backfill.
//
// It never returns an email address, whatever the row holds: both fields pass
// through WithoutAddress. Ledger account names are written from this value.
func (u *User) DisplayName() string {
	if nickname := WithoutAddress(u.Nickname); nickname != "" {
		return nickname
	}
	return FirstName(u.PublicName())
}

// PublicName is the full name as another member may see it: the stored name
// with any email address cut out. Admin member management shows the stored one.
func (u *User) PublicName() string {
	return WithoutAddress(u.Name)
}

// FirstName takes the leading word of a full name, falling back to the whole
// string when there is nothing to split — a mononym is a first name.
func FirstName(name string) string {
	first, _, found := strings.Cut(strings.TrimSpace(name), " ")
	if !found || first == "" {
		return strings.TrimSpace(name)
	}
	return first
}
