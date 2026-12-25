package services

import (
	"errors"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RSVPService owns capacity and waitlist promotion without notification side effects.
type RSVPService struct{}

var errRSVPMemberNotApproved = errors.New("player must be an approved member")

func NewRSVPService() *RSVPService {
	return &RSVPService{}
}

type RSVPInput struct {
	SessionID uuid.UUID
	UserID    uuid.UUID
	Status    models.RSVPStatus
}

// CreateOrUpdateRSVP creates or updates an RSVP.
//
// Capacity is enforced here: once a session has MaxPlayers confirmed players, further
// "in" requests are accepted as "waitlisted" instead. Admins bypass the cap. Freeing a
// confirmed spot promotes the longest-waiting player automatically.
func (s *RSVPService) CreateOrUpdateRSVP(input RSVPInput, byAdmin bool) (*models.RSVP, error) {
	if input.UserID == uuid.Nil {
		return nil, errRSVPMemberNotApproved
	}
	var rsvp models.RSVP

	err := s.withRSVPLocks(input.SessionID, input.UserID, func(tx *gorm.DB, session models.Session) error {
		if session.Status != models.SessionStatusOpen {
			return errors.New("session is not open for RSVPs")
		}

		now := utils.NowInSydney()
		isLate := now.After(session.RSVPDeadline)

		if !byAdmin && input.Status == models.RSVPStatusIn &&
			(session.StartsAt == nil || !now.Before(*session.StartsAt)) {
			return errors.New("cannot mark IN once the session has started")
		}

		existing := true
		result := tx.Where("session_id = ? AND user_id = ?", input.SessionID, input.UserID).First(&rsvp)
		if result.Error != nil {
			if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
				return result.Error
			}
			existing = false
		}

		if existing && !byAdmin && isLate &&
			rsvp.Status == models.RSVPStatusIn && input.Status != models.RSVPStatusIn {
			return errors.New("cannot change RSVP from IN after deadline")
		}

		wasConfirmed := existing && rsvp.Status == models.RSVPStatusIn

		// Only new attendance requests compete for capacity. An IN retry must
		// retain its confirmed place, even when an admin has exceeded the cap.
		status := input.Status
		if status == models.RSVPStatusIn && !byAdmin && !wasConfirmed {
			confirmed, err := countConfirmed(tx, input.SessionID)
			if err != nil {
				return err
			}
			if confirmed >= session.MaxPlayers {
				status = models.RSVPStatusWaitlisted
			}
		}

		if existing {
			// A previous OUT/Maybe response can become a late attendance request.
			// Keep the flag once set, including while a player waits for a spot.
			if isLate && input.Status == models.RSVPStatusIn &&
				rsvp.Status != models.RSVPStatusIn && rsvp.Status != models.RSVPStatusWaitlisted {
				rsvp.IsLateRSVP = true
			}
			if status == models.RSVPStatusWaitlisted && rsvp.Status != models.RSVPStatusWaitlisted {
				// Queue order starts when attendance is requested, not when an
				// earlier OUT/Maybe response was recorded. Retries keep their place.
				rsvp.RSVPTimestamp = now
			}
			rsvp.Status = status
			if byAdmin {
				rsvp.AddedByAdmin = true
			}
			if err := tx.Save(&rsvp).Error; err != nil {
				return err
			}
		} else {
			rsvp = models.RSVP{
				SessionID:     input.SessionID,
				UserID:        input.UserID,
				Status:        status,
				RSVPTimestamp: now,
				IsLateRSVP:    isLate,
				AddedByAdmin:  byAdmin,
			}
			if err := tx.Create(&rsvp).Error; err != nil {
				return err
			}
		}

		// Giving up a confirmed spot lets the next waitlisted player in.
		if wasConfirmed && status != models.RSVPStatusIn {
			return promoteWithinTx(tx, session)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	if err := database.DB.Preload("User").First(&rsvp, "id = ?", rsvp.ID).Error; err != nil {
		return nil, err
	}
	s.fillWaitlistPosition(&rsvp)

	return &rsvp, nil
}

// DeleteRSVP removes an RSVP, promoting from the waitlist if a spot is freed.
func (s *RSVPService) DeleteRSVP(sessionID, userID uuid.UUID, byAdmin bool) error {
	return s.withSessionLock(sessionID, func(tx *gorm.DB, session models.Session) error {
		err := deleteRSVPWithin(tx, session, userID, byAdmin)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("RSVP not found")
		}
		return err
	})
}

// deleteRSVPWithin releases a place under the caller's session lock.
func deleteRSVPWithin(tx *gorm.DB, session models.Session, userID uuid.UUID, byAdmin bool) error {
	if session.Status == models.SessionStatusCancelled {
		return errors.New("cancelled session RSVPs must be retained")
	}
	var rsvp models.RSVP
	if err := tx.Where("session_id = ? AND user_id = ?", session.ID, userID).First(&rsvp).Error; err != nil {
		return err
	}
	if !byAdmin && utils.NowInSydney().After(session.RSVPDeadline) && rsvp.Status == models.RSVPStatusIn {
		return errors.New("cannot remove IN RSVP after deadline")
	}
	if err := tx.Delete(&rsvp).Error; err != nil {
		return err
	}
	if rsvp.Status == models.RSVPStatusIn {
		return promoteWithinTx(tx, session)
	}
	return nil
}

// PromoteFromWaitlist fills any free spots from the waitlist. Call it after the
// session's capacity grows (for example when an admin adds a court).
func (s *RSVPService) PromoteFromWaitlist(sessionID uuid.UUID) error {
	return s.withSessionLock(sessionID, promoteWithinTx)
}

// withSessionLock runs fn with the session row locked FOR UPDATE, so concurrent
// RSVPs cannot both claim the last spot. Promotion stays inside the transaction.
func (s *RSVPService) withSessionLock(
	sessionID uuid.UUID,
	fn func(tx *gorm.DB, session models.Session) error,
) error {
	return s.withRSVPLocks(sessionID, uuid.Nil, fn)
}

// RSVP writes lock the member or guest payer before the session. Member removal
// takes the same locks in the same order.
func (s *RSVPService) withRSVPLocks(
	sessionID, memberID uuid.UUID,
	fn func(tx *gorm.DB, session models.Session) error,
) error {
	var session models.Session

	return database.DB.Transaction(func(tx *gorm.DB) error {
		if memberID != uuid.Nil {
			var member models.User
			err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
				Where("id = ? AND membership_status = ?", memberID, models.MembershipApproved).First(&member).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errRSVPMemberNotApproved
			}
			if err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&session, "id = ?", sessionID).Error; err != nil {
			return errors.New("session not found")
		}

		return fn(tx, session)
	})
}

// countConfirmed counts the players holding a confirmed spot in a session.
func countConfirmed(db *gorm.DB, sessionID uuid.UUID) (int, error) {
	var n int64
	if err := db.Model(&models.RSVP{}).
		Where("session_id = ? AND status = ?", sessionID, models.RSVPStatusIn).
		Count(&n).Error; err != nil {
		return 0, err
	}
	var guests int64
	if err := db.Model(&models.GuestRSVP{}).Where("session_id = ? AND status = ?", sessionID, models.RSVPStatusIn).Count(&guests).Error; err != nil {
		return 0, err
	}
	return int(n + guests), nil
}

// promoteWithinTx moves the longest-waiting players into any free spots. The caller
// must already hold the session row lock.
func promoteWithinTx(tx *gorm.DB, session models.Session) error {
	if session.Status == models.SessionStatusCancelled {
		return nil
	}
	confirmed, err := countConfirmed(tx, session.ID)
	if err != nil {
		return err
	}

	spots := session.MaxPlayers - confirmed
	if spots <= 0 {
		return nil
	}

	var waiting []models.RSVP
	if err := tx.Where("session_id = ? AND status = ?", session.ID, models.RSVPStatusWaitlisted).
		Order(waitlistOrder).
		Limit(spots).
		Find(&waiting).Error; err != nil {
		return err
	}

	if len(waiting) == 0 {
		return nil
	}

	rsvpIDs := make([]uuid.UUID, 0, len(waiting))
	for _, r := range waiting {
		rsvpIDs = append(rsvpIDs, r.ID)
	}

	return tx.Model(&models.RSVP{}).
		Where("id IN ?", rsvpIDs).
		Update("status", models.RSVPStatusIn).Error
}

// waitlistOrder is the single definition of queue order: earliest RSVP first, with
// id breaking ties so promotion and displayed position always agree.
const waitlistOrder = "rsvp_timestamp ASC, id ASC"

// GetRSVPsForSession returns all RSVPs for a session, ordered by timestamp
func (s *RSVPService) GetRSVPsForSession(sessionID uuid.UUID) ([]models.RSVP, error) {
	var rsvps []models.RSVP
	if err := database.DB.Where("session_id = ?", sessionID).
		Preload("User").
		Order(waitlistOrder).
		Find(&rsvps).Error; err != nil {
		return nil, err
	}

	AssignWaitlistPositions(rsvps)

	return rsvps, nil
}

// GetUserRSVPForSession returns a user's RSVP for a session
func (s *RSVPService) GetUserRSVPForSession(sessionID, userID uuid.UUID) (*models.RSVP, error) {
	var rsvp models.RSVP
	if err := database.DB.Where("session_id = ? AND user_id = ?", sessionID, userID).
		First(&rsvp).Error; err != nil {
		return nil, err
	}
	s.fillWaitlistPosition(&rsvp)
	return &rsvp, nil
}

// fillWaitlistPosition sets the 1-based queue position on a waitlisted RSVP, reading
// it off the same ordered queue that promotion uses.
func (s *RSVPService) fillWaitlistPosition(rsvp *models.RSVP) {
	if rsvp.Status != models.RSVPStatusWaitlisted {
		rsvp.WaitlistPosition = 0
		return
	}

	var waiting []models.RSVP
	if err := database.DB.
		Where("session_id = ? AND status = ?", rsvp.SessionID, models.RSVPStatusWaitlisted).
		Order(waitlistOrder).
		Find(&waiting).Error; err != nil {
		return
	}

	AssignWaitlistPositions(waiting)
	for _, w := range waiting {
		if w.ID == rsvp.ID {
			rsvp.WaitlistPosition = w.WaitlistPosition
			return
		}
	}
}

// RSVPSummary contains summary statistics for a session's RSVPs
type RSVPSummary struct {
	TotalIn         int `json:"total_in"`
	TotalOut        int `json:"total_out"`
	TotalMaybe      int `json:"total_maybe"`
	TotalWaitlisted int `json:"total_waitlisted"`
	MaxPlayers      int `json:"max_players"`
	SpotsLeft       int `json:"spots_left"`
}

// GetRSVPSummary returns summary statistics for a session
func (s *RSVPService) GetRSVPSummary(sessionID uuid.UUID) (*RSVPSummary, error) {
	var session models.Session
	if err := database.DB.First(&session, "id = ?", sessionID).Error; err != nil {
		return nil, err
	}

	var rows []struct {
		Status models.RSVPStatus
		N      int
	}
	if err := database.DB.Model(&models.RSVP{}).
		Select("status, count(*) as n").
		Where("session_id = ?", sessionID).
		Group("status").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	counts := make(map[models.RSVPStatus]int, len(rows))
	for _, r := range rows {
		counts[r.Status] = r.N
	}

	var guests []models.GuestRSVP
	if err := database.DB.Where("session_id = ?", sessionID).Find(&guests).Error; err != nil {
		return nil, err
	}
	for _, guest := range guests {
		counts[guest.Status]++
	}

	spotsLeft := session.MaxPlayers - counts[models.RSVPStatusIn]
	if spotsLeft < 0 {
		spotsLeft = 0
	}

	return &RSVPSummary{
		TotalIn:         counts[models.RSVPStatusIn],
		TotalOut:        counts[models.RSVPStatusOut],
		TotalMaybe:      counts[models.RSVPStatusMaybe],
		TotalWaitlisted: counts[models.RSVPStatusWaitlisted],
		MaxPlayers:      session.MaxPlayers,
		SpotsLeft:       spotsLeft,
	}, nil
}

// AssignWaitlistPositions numbers the waitlisted entries in a slice that is already
// ordered by rsvp_timestamp ascending.
func AssignWaitlistPositions(rsvps []models.RSVP) {
	position := 0
	for i := range rsvps {
		if rsvps[i].Status == models.RSVPStatusWaitlisted {
			position++
			rsvps[i].WaitlistPosition = position
		}
	}
}
