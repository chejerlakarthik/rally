package services

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RSVPCanceller withdraws a member from a session. UserService needs it when
// removing a member: a removed player still holding a confirmed spot in an
// upcoming session blocks someone who could actually turn up.
//
// It is an interface rather than a *RSVPService so that removal does not drag
// the notification fan-out into every test that touches membership. The concrete
// implementation is RSVPService, which owns the session row lock and the
// waitlist promotion that freeing a spot triggers.
type RSVPCanceller interface {
	DeleteRSVP(sessionID, userID uuid.UUID, byAdmin bool) error
}

type UserService struct {
	adminEmail string
	rsvps      RSVPCanceller
}

func NewUserService(adminEmail string) *UserService {
	return &UserService{adminEmail: adminEmail}
}

// WithRSVPs supplies the canceller used when removing a member. Without it,
// removal still succeeds but leaves the member's upcoming RSVPs in place.
func (s *UserService) WithRSVPs(rsvps RSVPCanceller) *UserService {
	s.rsvps = rsvps
	return s
}

// NormalizeEmail puts an address into the one form the database stores and
// compares. Google hands back mixed case often enough that matching an invite
// literally would miss.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ErrEmailAlreadyLinked is returned when a second Auth0 identity turns up for an
// email that is already bound to one. Adopting the row would hand one person's
// balance and history to whoever else can prove control of the address.
var ErrEmailAlreadyLinked = errors.New("this email is already linked to a different sign-in")

// ErrInviteEmailNotVerified is returned when someone tries to claim an
// outstanding invite with an unverified email. Invites are addressed by email,
// so an unverified one is not proof of anything.
var ErrInviteEmailNotVerified = errors.New("verify your email address with your provider, then sign in again")

// RegisterUser binds an Auth0 identity to a user row and reports whether it had
// to create one.
//
// Two paths land here. Most people arrive unannounced and become a pending join
// request. Someone an admin invited already has a row — approved, with a role
// and a ledger account waiting — and adopting it is what makes the invite mean
// anything: they sign in and are simply in, rather than queueing for an approval
// that has already been given.
//
// The email MUST come from Auth0 (token claims or /userinfo), never from the request
// body: it decides admin auto-promotion and which invite is claimed, so a
// client-supplied value would let anyone mint an admin account or take over
// someone else's invitation.
func (s *UserService) RegisterUser(profile *Auth0Profile) (*models.User, bool, error) {
	email := NormalizeEmail(profile.Email)

	existing, err := s.FindByEmail(email)
	if err != nil {
		return nil, false, err
	}

	if existing != nil {
		user, err := s.adoptInvite(existing, profile)
		return user, false, err
	}

	user := models.User{
		Auth0ID:          profile.Sub,
		Email:            email,
		Name:             models.NameFromProfile(profile.Name),
		ProfilePicture:   profile.Picture,
		Role:             models.RolePending,
		IsPlayer:         true,
		MembershipStatus: models.MembershipPending,
	}

	// Auto-promote the configured admin, but only on a verified email address.
	if s.adminEmail != "" && profile.EmailVerified && email == NormalizeEmail(s.adminEmail) {
		user.Role = models.RoleAdmin
		user.MembershipStatus = models.MembershipApproved
	}

	// The verified ADMIN_EMAIL bootstrap bypasses the ordinary approval path,
	// so it must create the same chargeable membership before returning. Keep
	// both rows atomic: a failed account create must not strand an approved
	// admin whose next login is refused by the profile missing-account guard.
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if user.IsApproved() {
			if err := lockFinancialTransactions(tx); err != nil {
				return err
			}
		}
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		if user.IsApproved() {
			// This user is new in this transaction; no existing account can need
			// adopting or repairing. Other membership paths remain unchanged.
			return tx.Create(&models.Account{
				Kind: models.AccountKindPlayer, UserID: &user.ID, Name: user.DisplayName(),
			}).Error
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}

	return &user, true, nil
}

// adoptInvite binds a real Auth0 subject to a row an admin created in advance.
//
// The admin's name and nickname win over Auth0's: they are what the club calls
// this person, and the invite is the more deliberate of the two. Google's
// picture fills in, because the admin never had one to give.
func (s *UserService) adoptInvite(existing *models.User, profile *Auth0Profile) (*models.User, error) {
	if existing.HasSignedIn() {
		return nil, ErrEmailAlreadyLinked
	}
	if !profile.EmailVerified {
		return nil, ErrInviteEmailNotVerified
	}

	// The claim owns the subject, and the name and picture only where the admin
	// left them empty. It writes role and status only in the ADMIN_EMAIL
	// bootstrap, which sets them on purpose. Everything else on the row may have
	// changed since `existing` was read and must not be written back.
	fields := map[string]interface{}{"auth0_id": profile.Sub}
	if existing.Name == "" {
		fields["name"] = models.NameFromProfile(profile.Name)
	}
	if existing.ProfilePicture == "" {
		fields["profile_picture"] = profile.Picture
	}
	if s.adminEmail != "" && existing.Email == NormalizeEmail(s.adminEmail) {
		fields["role"] = models.RoleAdmin
		fields["membership_status"] = models.MembershipApproved
	}

	// Matching the placeholder that was read makes the claim atomic: a second
	// sign-in that raced this one finds the row already bound.
	user, err := s.writeMemberColumns(existing.ID, fields, "auth0_id = ?", existing.Auth0ID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		// Lost the race. If the winner was this same person (two tabs, or a
		// repeated callback), the row is theirs and this is not a second claim.
		var current models.User
		if err := database.DB.First(&current, "id = ?", existing.ID).Error; err != nil {
			return nil, err
		}
		if current.Auth0ID != profile.Sub {
			return nil, ErrEmailAlreadyLinked
		}
		user = &current
	}

	if user.IsApproved() {
		if _, err := NewLedgerService().EnsurePlayerAccount(user.ID, user.DisplayName()); err != nil {
			return nil, err
		}
	}

	return user, nil
}

// writeMemberColumns updates only the given columns of one user, and only while
// the row still matches the condition the caller's decision was based on. It
// returns the row as stored afterwards, or nil when the condition no longer
// held and nothing was written.
//
// This is for status paths that can never take an approved admin away: the
// condition excludes an approved member, or the write only binds an identity.
// It is one statement with no other lock held, so it needs no place in the
// lock order. A path that can demote or remove an approved admin must use the
// admin roster guard instead (see lockAdminRoster).
func (s *UserService) writeMemberColumns(userID uuid.UUID, fields map[string]interface{}, condition string, args ...interface{}) (*models.User, error) {
	fields["updated_at"] = time.Now()
	result := database.DB.Model(&models.User{}).Where("id = ?", userID).Where(condition, args...).Updates(fields)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}
	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// FindByEmail looks a user up by address, case-insensitively, returning
// (nil, nil) when absent. Rows predating email normalization can be stored in
// whatever case Auth0 sent, so the comparison cannot be a plain equality.
func (s *UserService) FindByEmail(email string) (*models.User, error) {
	var user models.User
	err := database.DB.Where("LOWER(email) = ?", NormalizeEmail(email)).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// FindByAuth0ID looks up a user by Auth0 subject, returning (nil, nil) when absent.
func (s *UserService) FindByAuth0ID(auth0ID string) (*models.User, error) {
	var user models.User
	err := database.DB.Where("auth0_id = ?", auth0ID).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// SyncDisplayFields refreshes the cosmetic profile fields on an already-loaded user.
// Email, role and membership status are deliberately not touchable here.
func (s *UserService) SyncDisplayFields(user *models.User, name, profilePicture string) (*models.User, error) {
	return s.changeMemberFields(user.ID, memberWrite{}, func(tx *gorm.DB, current *models.User) (map[string]interface{}, error) {
		fields := map[string]interface{}{}
		// The name is shown to every member, so an address sent as a name is cut.
		if name = models.NameFromProfile(name); name != "" {
			fields["name"] = name
		}
		if profilePicture != "" {
			fields["profile_picture"] = profilePicture
		}
		return fields, nil
	})
}

// GetUserByID retrieves a user by ID
func (s *UserService) GetUserByID(id uuid.UUID) (*models.User, error) {
	var user models.User
	if err := database.DB.First(&user, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// UpdateProfileInput is what a member may change about themselves. Pointers so
// that saving one field does not blank the other.
type UpdateProfileInput struct {
	PhoneNumber *string
	Nickname    *string
}

// MaxNicknameLength matches the column, so an over-long value fails with a
// sentence rather than a driver error.
const MaxNicknameLength = 100

// UpdateProfile edits the fields a member owns: their phone number and the
// nickname the club sees them under.
//
// Nickname is deliberately self-service. It is what appears on the balances
// list and in settlement breakdowns, so the person it names is the right one to
// choose it; an admin can still correct it. Clearing it is allowed and falls
// back to their first name — see models.User.DisplayName.
func (s *UserService) UpdateProfile(userID uuid.UUID, input UpdateProfileInput) (*models.User, error) {
	return s.changeMemberFields(userID, memberWrite{}, func(tx *gorm.DB, current *models.User) (map[string]interface{}, error) {
		fields := map[string]interface{}{}
		if input.PhoneNumber != nil {
			fields["phone_number"] = strings.TrimSpace(*input.PhoneNumber)
		}
		if input.Nickname != nil {
			nickname := strings.TrimSpace(*input.Nickname)
			if err := validateTypedName("", nickname); err != nil {
				return nil, err
			}
			if len([]rune(nickname)) > MaxNicknameLength {
				return nil, fmt.Errorf("a nickname can be at most %d characters", MaxNicknameLength)
			}
			fields["nickname"] = nickname
		}
		return fields, nil
	})
}

// ListApprovedMembers returns all approved club members
func (s *UserService) ListApprovedMembers() ([]models.User, error) {
	var users []models.User
	if err := database.DB.Where("membership_status = ?", models.MembershipApproved).
		Order("COALESCE(NULLIF(nickname, ''), split_part(name, ' ', 1)) ASC").
		Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// ListPendingJoinRequests returns all pending membership requests
func (s *UserService) ListPendingJoinRequests() ([]models.User, error) {
	var users []models.User
	if err := database.DB.Where("membership_status = ?", models.MembershipPending).
		Order("created_at ASC").
		Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// ApproveJoinRequest approves a user's membership request
func (s *UserService) ApproveJoinRequest(userID uuid.UUID) (*models.User, error) {
	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		return nil, err
	}

	if user.MembershipStatus != models.MembershipPending {
		return nil, errors.New("user is not pending approval")
	}

	// Still-pending is rechecked in the write itself, so a decision made from a
	// stale read cannot replace a newer status or role.
	approved, err := s.writeMemberColumns(user.ID, map[string]interface{}{
		"membership_status": models.MembershipApproved,
		"role":              models.RolePlayer,
	}, "membership_status = ?", models.MembershipPending)
	if err != nil {
		return nil, err
	}
	if approved == nil {
		return nil, errors.New("user is not pending approval")
	}

	// A member without a ledger account cannot be topped up or charged. Creating
	// it here means that never has to be checked for at the point of use.
	if _, err := NewLedgerService().EnsurePlayerAccount(approved.ID, approved.DisplayName()); err != nil {
		return nil, err
	}

	return approved, nil
}

// RejectJoinRequest rejects a user's membership request
func (s *UserService) RejectJoinRequest(userID uuid.UUID) (*models.User, error) {
	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		return nil, err
	}

	if user.MembershipStatus != models.MembershipPending {
		return nil, errors.New("user is not pending approval")
	}

	// Only a still-pending row can be rejected, so this can never take approved
	// membership away from an admin.
	rejected, err := s.writeMemberColumns(user.ID, map[string]interface{}{
		"membership_status": models.MembershipRejected,
	}, "membership_status = ?", models.MembershipPending)
	if err != nil {
		return nil, err
	}
	if rejected == nil {
		return nil, errors.New("user is not pending approval")
	}

	return rejected, nil
}

// UpdateUserRole changes only a member's role (PUT /admin/users/:id/role).
//
// It shares one transaction and one rule set with the role field of
// UpdateMemberDetails: see changeMemberFields and roleChange. The write is a
// targeted column update, so a nickname or phone number saved at the same time
// is not reverted.
func (s *UserService) UpdateUserRole(userID uuid.UUID, role models.UserRole) (*models.User, error) {
	return s.changeMemberFields(userID, memberWrite{rosterGuard: true, roleOnly: true},
		func(tx *gorm.DB, current *models.User) (map[string]interface{}, error) {
			fields := map[string]interface{}{}
			if err := s.roleChange(tx, current, role, fields); err != nil {
				return nil, err
			}
			return fields, nil
		})
}

// --- admin member management ----------------------------------------------

// ErrMemberNotFound is returned for an id that matches no user row.
var ErrMemberNotFound = errors.New("member not found")

// InviteMemberInput is what an admin types to add someone who has not signed up.
type InviteMemberInput struct {
	Email       string
	Name        string
	Nickname    string
	PhoneNumber string
	Role        models.UserRole
}

// InviteMember adds an approved member ahead of their first sign-in.
//
// Login is Google OAuth, so there is no password to set and no account to create
// on their behalf. What this row does is reserve the identity: it carries the
// membership, the role and the ledger account, and RegisterUser hands all three
// over the moment they sign in with the matching verified email. Until then they
// are a member who simply has not turned up yet — they can be RSVP'd into
// sessions and settled against like anyone else.
func (s *UserService) InviteMember(input InviteMemberInput) (*models.User, error) {
	email := NormalizeEmail(input.Email)
	if err := validateEmail(email); err != nil {
		return nil, err
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, errors.New("name is required")
	}
	if err := validateTypedName(name, input.Nickname); err != nil {
		return nil, err
	}

	existing, err := s.FindByEmail(email)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("%s is already %s", email, describeMembership(existing))
	}

	role := input.Role
	if role == "" {
		role = models.RolePlayer
	}
	if role != models.RolePlayer && role != models.RoleAdmin {
		return nil, errors.New("invited members must be players or admins")
	}

	user := models.User{
		Auth0ID:          models.NewInvitePlaceholder(),
		Email:            email,
		Name:             name,
		Nickname:         strings.TrimSpace(input.Nickname),
		PhoneNumber:      strings.TrimSpace(input.PhoneNumber),
		Role:             role,
		IsPlayer:         true,
		MembershipStatus: models.MembershipApproved,
	}

	if err := database.DB.Create(&user).Error; err != nil {
		return nil, err
	}

	// Same reason approval creates one: a member without a ledger account cannot
	// be topped up or charged, and an invited member is chargeable immediately.
	if _, err := NewLedgerService().EnsurePlayerAccount(user.ID, user.DisplayName()); err != nil {
		return nil, err
	}

	return &user, nil
}

// UpdateMemberInput carries only the fields an admin may change. A nil pointer
// means "leave alone", which is what lets the form send a partial edit.
type UpdateMemberInput struct {
	Name        *string
	Nickname    *string
	PhoneNumber *string
	Email       *string
	Role        *models.UserRole
	IsPlayer    *bool
}

// UpdateMemberDetails edits a member on an admin's behalf.
//
// Email is editable only while the row is still an unclaimed invite. Once a real
// Auth0 subject is bound to it the address is the identity provider's to state,
// not ours: changing it here would not change how they sign in, and would
// silently move them in or out of the ADMIN_EMAIL auto-promotion rule.
func (s *UserService) UpdateMemberDetails(userID uuid.UUID, input UpdateMemberInput) (*models.User, error) {
	// Only a request that names a role can take an admin away, so only that
	// request queues on the roster guard.
	write := memberWrite{rosterGuard: input.Role != nil}
	return s.changeMemberFields(userID, write, func(tx *gorm.DB, current *models.User) (map[string]interface{}, error) {
		fields := map[string]interface{}{}
		if input.Name != nil {
			name := strings.TrimSpace(*input.Name)
			if name == "" {
				return nil, errors.New("name cannot be empty")
			}
			if err := validateTypedName(name, ""); err != nil {
				return nil, err
			}
			fields["name"] = name
		}
		if input.Nickname != nil {
			if err := validateTypedName("", *input.Nickname); err != nil {
				return nil, err
			}
			fields["nickname"] = strings.TrimSpace(*input.Nickname)
		}
		if input.PhoneNumber != nil {
			fields["phone_number"] = strings.TrimSpace(*input.PhoneNumber)
		}
		if input.IsPlayer != nil {
			fields["is_player"] = *input.IsPlayer
		}
		if input.Email != nil {
			email := NormalizeEmail(*input.Email)
			if email != current.Email {
				if current.HasSignedIn() {
					return nil, errors.New("email is managed by the member's sign-in provider and cannot be changed here")
				}
				if err := validateEmail(email); err != nil {
					return nil, err
				}
				var clash models.User
				err := tx.Where("LOWER(email) = ? AND id <> ?", email, current.ID).First(&clash).Error
				if err == nil {
					return nil, fmt.Errorf("%s is already %s", email, describeMembership(&clash))
				}
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, err
				}
				fields["email"] = email
			}
		}
		if input.Role != nil {
			if err := s.roleChange(tx, current, *input.Role, fields); err != nil {
				return nil, err
			}
		}
		return fields, nil
	})
}

// memberWrite says which locks one member write needs.
type memberWrite struct {
	// rosterGuard queues the write on the admin roster guard. Required for any
	// write that may change a role.
	rosterGuard bool
	// roleOnly marks a write that touches no name, nickname or email. It needs
	// neither the player account lock nor an account rename.
	roleOnly bool
}

// changeMemberFields owns the transaction for profile and role writes. The
// callback may validate against the locked member and return only fields this
// request owns; it must not write or acquire additional user/session locks.
//
// Lock order: transactions table intent, admin roster guard (role writes only),
// user NO KEY UPDATE, player account FOR UPDATE.
func (s *UserService) changeMemberFields(userID uuid.UUID, write memberWrite, fieldsFor func(*gorm.DB, *models.User) (map[string]interface{}, error)) (*models.User, error) {
	var user models.User
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockFinancialTransactions(tx); err != nil {
			return err
		}
		if write.rosterGuard {
			if err := lockAdminRoster(tx); err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).First(&user, "id = ?", userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrMemberNotFound
			}
			return err
		}
		fields, err := fieldsFor(tx, &user)
		if err != nil {
			return err
		}

		if !write.roleOnly {
			// Updating unique email upgrades the user tuple lock even after NO KEY
			// UPDATE. Lock the account first so a pre-F005 settlement holding it can
			// finish ChargeLine's KEY SHARE foreign-key check while we wait here.
			var account models.Account
			err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("user_id = ? AND kind = ?", user.ID, models.AccountKindPlayer).First(&account).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if user.IsApproved() {
					return errors.New("member has no player account — repair their membership account before editing")
				}
			} else if err != nil {
				return err
			}
		}

		fields["updated_at"] = time.Now()
		if err := tx.Model(&models.User{}).Where("id = ?", user.ID).Updates(fields).Error; err != nil {
			return err
		}
		if err := tx.First(&user, "id = ?", user.ID).Error; err != nil {
			return err
		}
		if write.roleOnly {
			return nil
		}
		return syncAccountName(tx, &user)
	})
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// RemoveMember takes a member out of the club.
//
// The row survives — see models.MembershipRemoved for why — so this revokes
// access rather than deleting a person. Guest payment obligations must be
// reassigned before removal. The club and the member must be square, because
// a removed member drops off the balances list and an unsettled figure there
// would simply vanish from view; and
// their spots in upcoming sessions have to be given back, because a player who
// is no longer in the club will not be turning up to use them.
func (s *UserService) RemoveMember(userID, actorID uuid.UUID) (*models.User, error) {
	var user models.User
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		// Same order as a role change: table intent, roster guard, then the user.
		if err := lockFinancialTransactions(tx); err != nil {
			return err
		}
		if err := lockAdminRoster(tx); err != nil {
			return err
		}
		// NO KEY UPDATE blocks guest payer SHARE locks without blocking the
		// foreign-key checks in the RSVP cancellation transactions below.
		if err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).First(&user, "id = ?", userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrMemberNotFound
			}
			return err
		}
		if user.ID == actorID {
			return errors.New("you cannot remove yourself")
		}
		if user.MembershipStatus == models.MembershipRemoved {
			return errors.New("member has already been removed")
		}
		if err := guardLastAdmin(tx, &user); err != nil {
			return err
		}

		var guestCount int64
		if err := tx.Model(&models.GuestRSVP{}).
			Joins("JOIN sessions ON sessions.id = guest_rsvps.session_id").
			Where("guest_rsvps.charged_to_user_id = ? AND guest_rsvps.status = ? AND sessions.status <> ?", user.ID, models.RSVPStatusIn, models.SessionStatusCancelled).
			Where("NOT EXISTS (SELECT 1 FROM settlements WHERE settlements.session_id = sessions.id AND settlements.reversed_at IS NULL)").
			Count(&guestCount).Error; err != nil {
			return err
		}
		if guestCount > 0 {
			return fmt.Errorf("%s pays for %d confirmed guest booking(s). Assign a replacement payer in those sessions before removing this member", user.DisplayName(), guestCount)
		}
		balance, err := NewLedgerService().BalanceOfUser(user.ID)
		if err != nil {
			return err
		}
		if balance != 0 {
			return fmt.Errorf("%s still has a balance of %s — settle up (record a withdrawal or top-up) before removing them", user.DisplayName(), formatCentsForHumans(balance))
		}
		// Check guest obligations before releasing any of the member's places.
		if err := s.cancelUpcomingRSVPs(user.ID); err != nil {
			return err
		}
		// Write only the columns removal owns, never the whole row.
		user.MembershipStatus = models.MembershipRemoved
		user.Role = models.RolePending
		user.UpdatedAt = time.Now()
		return tx.Model(&models.User{}).Where("id = ?", user.ID).Updates(map[string]interface{}{
			"membership_status": user.MembershipStatus,
			"role":              user.Role,
			"updated_at":        user.UpdatedAt,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// ReinstateMember puts a removed member back in the club. Their ledger history
// was never deleted, so they come back to the balance they left with — which,
// removal having required it to be zero, is zero.
func (s *UserService) ReinstateMember(userID uuid.UUID) (*models.User, error) {
	user, err := s.getMember(userID)
	if err != nil {
		return nil, err
	}

	if user.MembershipStatus != models.MembershipRemoved {
		return nil, errors.New("member has not been removed")
	}

	reinstated, err := s.writeMemberColumns(user.ID, map[string]interface{}{
		"membership_status": models.MembershipApproved,
		"role":              models.RolePlayer,
	}, "membership_status = ?", models.MembershipRemoved)
	if err != nil {
		return nil, err
	}
	if reinstated == nil {
		return nil, errors.New("member has not been removed")
	}

	if _, err := NewLedgerService().EnsurePlayerAccount(reinstated.ID, reinstated.DisplayName()); err != nil {
		return nil, err
	}

	return reinstated, nil
}

// ListAllMembers returns every user row, newest membership decisions last.
// Unlike ListApprovedMembers this deliberately includes pending, rejected and
// removed rows: the admin screen is where those are acted on.
func (s *UserService) ListAllMembers() ([]models.User, error) {
	var users []models.User
	if err := database.DB.Order("COALESCE(NULLIF(nickname, ''), split_part(name, ' ', 1)) ASC").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// --- helpers ---------------------------------------------------------------

func (s *UserService) getMember(userID uuid.UUID) (*models.User, error) {
	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemberNotFound
		}
		return nil, err
	}
	return &user, nil
}

// adminRosterLockKey names the transaction-scoped advisory lock that
// serializes every write able to take an approved admin away (F002). It is one
// club-wide key, never a per-user key. The Splitwise import owns 724359681.
const adminRosterLockKey int64 = 724359682

// lockAdminRoster queues the transaction on the admin roster guard until it
// commits or rolls back.
//
// Its place in the lock order is after the transactions table intent and before
// any user row. Only role changes and removal take it, always at that point, so
// two of them never hold user rows while waiting for each other. Money, RSVP
// and guest-payer transactions never take it, so they meet a role change only
// on user and account rows, which both sides lock in the same order.
func lockAdminRoster(tx *gorm.DB) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(?)", adminRosterLockKey).Error
}

// ErrLastAdmin refuses a change that would leave the club with no approved
// admin. With none left, nobody can open the admin tools to promote one, and
// recovery needs an operator (see DEPLOY.md, "Recover a club with no admin").
var ErrLastAdmin = errors.New("this is the club's only admin — promote someone else first")

// ErrAdminNeedsApproval refuses to give the admin role to a member whose
// membership is not approved. Middleware trusts the role only together with
// approval, so such a row would be an admin in waiting.
var ErrAdminNeedsApproval = errors.New("only an approved member can be made an admin")

// roleChange is the one rule set for changing a role, shared by the role route
// and the member-edit route. It adds the role to fields when it changes.
//
// The caller must hold the admin roster guard and the member's row lock, and
// current must be the row read under that lock.
func (s *UserService) roleChange(tx *gorm.DB, current *models.User, role models.UserRole, fields map[string]interface{}) error {
	switch role {
	case models.RolePending, models.RolePlayer, models.RoleAdmin:
	default:
		return fmt.Errorf("unknown role %q", role)
	}
	if role == models.RoleAdmin {
		if !current.IsApproved() {
			return ErrAdminNeedsApproval
		}
	} else if err := guardLastAdmin(tx, current); err != nil {
		return err
	}
	if role != current.Role {
		fields["role"] = role
	}
	return nil
}

// guardLastAdmin refuses to take the admin role or approved membership away
// from the last approved admin. Call it before any such write, in a transaction
// that already holds the admin roster guard and the member's row lock. The
// count runs through tx, so it sees every earlier holder's committed result.
func guardLastAdmin(tx *gorm.DB, user *models.User) error {
	if user.Role != models.RoleAdmin || !user.IsApproved() {
		return nil
	}

	var others int64
	if err := tx.Model(&models.User{}).
		Where("role = ? AND membership_status = ? AND id <> ?",
			models.RoleAdmin, models.MembershipApproved, user.ID).
		Count(&others).Error; err != nil {
		return err
	}
	if others == 0 {
		return ErrLastAdmin
	}
	return nil
}

// cancelUpcomingRSVPs withdraws a member from every session still ahead of them,
// promoting whoever was waiting behind them. Sessions already played are left
// alone: they are history, and settlement may already have charged for them.
func (s *UserService) cancelUpcomingRSVPs(userID uuid.UUID) error {
	if s.rsvps == nil {
		return nil
	}

	var sessionIDs []uuid.UUID
	err := database.DB.Model(&models.RSVP{}).
		Joins("JOIN sessions ON sessions.id = rsvps.session_id").
		Where("rsvps.user_id = ? AND sessions.starts_at > ? AND sessions.status <> ?",
			userID, time.Now(), models.SessionStatusCancelled).
		Pluck("rsvps.session_id", &sessionIDs).Error
	if err != nil {
		return err
	}

	for _, sessionID := range sessionIDs {
		if err := s.rsvps.DeleteRSVP(sessionID, userID, true); err != nil {
			return fmt.Errorf("failed to release their spot in an upcoming session: %w", err)
		}
	}
	return nil
}

// syncAccountName keeps the ledger's copy of a member's name in step with the
// name they are displayed under everywhere else.
func syncAccountName(tx *gorm.DB, user *models.User) error {
	return tx.Model(&models.Account{}).
		Where("user_id = ? AND kind = ?", user.ID, models.AccountKindPlayer).
		Update("name", user.DisplayName()).Error
}

// ErrNameHasAddress and ErrNicknameHasAddress refuse a typed name that holds an
// email address. Names and nicknames are shown to every member, so an address
// in one would hand it to the whole club. A typed value is refused with a
// sentence the person can act on, never silently rewritten.
var (
	ErrNameHasAddress     = errors.New("a name cannot contain an email address or the @ sign")
	ErrNicknameHasAddress = errors.New("a nickname cannot contain an email address or the @ sign")
)

func validateTypedName(name, nickname string) error {
	if models.HasAddress(name) {
		return ErrNameHasAddress
	}
	if models.HasAddress(nickname) {
		return ErrNicknameHasAddress
	}
	return nil
}

func validateEmail(email string) error {
	if email == "" {
		return errors.New("email is required")
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return errors.New("that does not look like an email address")
	}
	return nil
}

// describeMembership phrases an existing row for a duplicate-email message, so
// the admin is told whether to approve, reinstate or leave well alone rather
// than just that something is in the way.
func describeMembership(user *models.User) string {
	switch user.MembershipStatus {
	case models.MembershipApproved:
		if user.HasSignedIn() {
			return "a member"
		}
		return "invited and waiting for their first sign-in"
	case models.MembershipPending:
		return "waiting for their join request to be approved"
	case models.MembershipRejected:
		return "a rejected join request"
	case models.MembershipRemoved:
		return "a removed member — reinstate them instead"
	default:
		return "already registered"
	}
}

// formatCentsForHumans renders a balance for an error message. Display is the
// only place cents become dollars.
func formatCentsForHumans(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
