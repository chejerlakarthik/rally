package services

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CancelUnplayedSession records a retrospective cancellation without announcing
// an old date or posting a zero-value settlement. The session lock is shared
// with settlement and game creation, so recorded play cannot race this check.
func (s *ExpenseService) CancelUnplayedSession(id uuid.UUID, reason string, actor *models.User) (*models.Session, error) {
	if err := requireExpenseAdmin(actor); err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > MaxCancellationReasonLength {
		return nil, newLedgerError("invalid_reason", 400, "Cancellation reason must be at most 1000 characters.")
	}
	var session models.Session
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, "id = ?", id).Error; err != nil {
			return err
		}
		if err := rejectImportedSettlement(tx, id); err != nil {
			return err
		}
		if session.StartsAt == nil || session.EndsAt == nil || session.EndsAt.After(time.Now()) {
			return ErrNotSettleable("Only finished sessions can be marked as unplayed here. Use Manage sessions to cancel an upcoming session.")
		}
		var settlements, games int64
		if err := tx.Model(&models.Settlement{}).Where("session_id = ?", id).Count(&settlements).Error; err != nil {
			return err
		}
		if settlements > 0 {
			return newLedgerError("session_has_settlements", 409, "This session has recorded expenses, including any reversed expenses. Review its settlement history before correcting its status.")
		}
		if err := tx.Model(&models.GameResult{}).Where("session_id = ?", id).Count(&games).Error; err != nil {
			return err
		}
		if games > 0 {
			return newLedgerError("session_has_games", 409, "This session has recorded game results, including any voided results. Review its game history before correcting its status.")
		}
		if session.Status == models.SessionStatusCancelled {
			return nil
		}
		session.Status = models.SessionStatusCancelled
		session.CancellationReason = reason
		return tx.Save(&session).Error
	})
	if err != nil {
		return nil, err
	}
	return &session, nil
}
