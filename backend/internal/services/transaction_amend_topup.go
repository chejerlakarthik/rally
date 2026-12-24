package services

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type TopupFields struct {
	UserID      uuid.UUID `json:"user_id"`
	AmountCents int64     `json:"amount_cents"`
	OccurredOn  string    `json:"occurred_on"`
	Description string    `json:"description"`
}

type TopupAmendSeed struct {
	Input      TopupFields `json:"input"`
	MemberName string      `json:"member_name"`
}

type TopupBalanceEffect struct {
	UserID      uuid.UUID `json:"user_id"`
	MemberName  string    `json:"member_name"`
	BeforeCents int64     `json:"before_cents"`
	AfterCents  int64     `json:"after_cents"`
}

func loadTopup(db *gorm.DB, original *models.Transaction) (TopupFields, error) {
	var movements []struct {
		Kind        models.AccountKind
		UserID      *uuid.UUID
		AmountCents int64
	}
	if err := db.Table("ledger_entries e").Select("a.kind, a.user_id, e.amount_cents").
		Joins("JOIN accounts a ON a.id = e.account_id").
		Where("e.transaction_id = ?", original.ID).Scan(&movements).Error; err != nil {
		return TopupFields{}, err
	}
	input := TopupFields{OccurredOn: original.OccurredAt.In(utils.SydneyLocation).Format("2006-01-02"), Description: original.Description}
	var bank int64
	for _, movement := range movements {
		switch movement.Kind {
		case models.AccountKindPlayer:
			if movement.UserID != nil {
				input.UserID = *movement.UserID
				input.AmountCents = movement.AmountCents
			}
		case models.AccountKindBank:
			bank = movement.AmountCents
		}
	}
	if len(movements) != 2 || input.UserID == uuid.Nil || bank <= 0 || bank > MoneyMaxCents || bank != input.AmountCents {
		return TopupFields{}, errNotCorrectable("This top-up cannot be reconciled to its original bank and member entries.")
	}
	return input, nil
}

// topupReviewWithin locks the exact version and affected accounts before
// reading balances. A nil replacement represents the original's exact inverse.
func (c *TransactionCorrector) topupReviewWithin(tx *gorm.DB, originalID uuid.UUID, replacement *TopupFields, createAccount bool) (*AmendPreview, error) {
	var original models.Transaction
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&original, "id = ?", originalID).Error; err != nil {
		return nil, err
	}
	reversed, err := isReversed(tx, originalID)
	if err != nil {
		return nil, err
	}
	if reversed {
		return nil, errNotCurrent()
	}
	before, err := loadTopup(tx, &original)
	if err != nil {
		return nil, err
	}

	memberIDs := []uuid.UUID{before.UserID}
	newAmounts := map[uuid.UUID]int64{}
	var nextTotal int64
	if replacement != nil {
		if replacement.UserID == uuid.Nil || replacement.AmountCents <= 0 || replacement.AmountCents > MoneyMaxCents {
			return nil, moneyInputError("Choose a member and enter a positive top-up amount.")
		}
		if len(replacement.Description) > 1000 {
			return nil, moneyInputError("Keep the note to 1,000 bytes or fewer.")
		}
		date, err := utils.ParseDateInSydney(replacement.OccurredOn)
		if err != nil || date.After(utils.NowInSydney()) {
			return nil, moneyInputError("Enter a Sydney date that is today or earlier.")
		}
		if *replacement == before {
			return nil, errNoChange()
		}
		if replacement.UserID != before.UserID {
			memberIDs = append(memberIDs, replacement.UserID)
			var member models.User
			err := tx.First(&member, "id = ?", replacement.UserID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !member.IsApproved()) {
				return nil, moneyInputError("Choose an approved member.")
			}
			if err != nil {
				return nil, err
			}
			if createAccount {
				if _, err := ensurePlayerAccount(tx, member.ID, member.DisplayName()); err != nil {
					return nil, err
				}
			}
		}
		newAmounts[replacement.UserID] = replacement.AmountCents
		nextTotal = replacement.AmountCents
	}
	if err := lockAmendAccounts(tx, memberIDs); err != nil {
		return nil, err
	}
	changes, err := buildAmendChanges(tx, map[uuid.UUID]int64{before.UserID: before.AmountCents}, newAmounts, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := rejectRemovedMemberChanges(tx, changes); err != nil {
		return nil, err
	}
	assets, err := assetsWithin(tx, c.ledger)
	if err != nil {
		return nil, err
	}
	after := assets
	after.BankCents, err = reviewedTopupBalance(assets.BankCents, nextTotal-before.AmountCents)
	if err != nil {
		return nil, err
	}
	preview := &AmendPreview{Kind: original.Kind, TransactionID: original.ID, Title: original.Description,
		OldTotalCents: before.AmountCents, NewTotalCents: nextTotal, Changes: changes,
		Assets: AmendAssetChange{Before: assets, After: after}}
	for _, change := range changes {
		balance, err := balanceWithin(tx, change.UserID)
		if err != nil {
			return nil, err
		}
		afterBalance, err := reviewedTopupBalance(balance, change.NewCents-change.OldCents)
		if err != nil {
			return nil, err
		}
		preview.TopupBalances = append(preview.TopupBalances, TopupBalanceEffect{
			UserID: change.UserID, MemberName: change.MemberName, BeforeCents: balance,
			AfterCents: afterBalance,
		})
	}
	// Bind the bank and member balances that were shown alongside the inputs.
	balanceStamp, err := json.Marshal(struct {
		Bank    int64
		Members []TopupBalanceEffect
	}{assets.BankCents, preview.TopupBalances})
	if err != nil {
		return nil, err
	}
	preview.Fingerprint = amendFingerprint(original.ID, original.Kind, replacement, string(balanceStamp), preview)
	return preview, nil
}

func reviewedTopupBalance(before, delta int64) (int64, error) {
	if before < -MoneyMaxCents || before > MoneyMaxCents {
		return 0, moneyInputError("The balance is outside the supported range for a top-up correction.")
	}
	after := before + delta
	if after < -MoneyMaxCents || after > MoneyMaxCents {
		return 0, moneyInputError("The corrected balance would be outside the supported range.")
	}
	return after, nil
}

func (c *TransactionCorrector) amendTopupWithin(tx *gorm.DB, original *models.Transaction, input TopupFields, run amendRun) (*amendOutcome, error) {
	input.Description = strings.TrimSpace(input.Description)
	preview, err := c.topupReviewWithin(tx, original.ID, &input, !run.preview)
	if err != nil {
		return nil, err
	}
	outcome := &amendOutcome{preview: *preview}
	if run.preview {
		return outcome, nil
	}
	occurredAt := original.OccurredAt
	if input.OccurredOn != occurredAt.In(utils.SydneyLocation).Format("2006-01-02") {
		occurredAt, err = utils.ParseDateInSydney(input.OccurredOn)
		if err != nil {
			return nil, err
		}
	}
	bank, err := c.ledger.ClubAccountID(tx, models.AccountKindBank)
	if err != nil {
		return nil, err
	}
	var player models.Account
	if err := tx.Where("kind = ? AND user_id = ?", models.AccountKindPlayer, input.UserID).First(&player).Error; err != nil {
		return nil, err
	}
	first, second := int16(0), int16(1)
	outcome.reversal, err = c.ledger.reverseTransactionWithin(tx, original.ID, run.actor.ID, reversalOptions{
		Description: "Amendment of " + original.Description, Reason: run.reason,
		MoneyOperationID: run.operationID, OperationStep: &first, Amend: true,
	})
	if err != nil {
		return nil, err
	}
	outcome.replacement, err = c.ledger.PostWithin(tx, PostInput{
		Kind: models.TxnPlayerTopup, CorrectsTransactionID: &original.ID, CorrectionReason: run.reason,
		MoneyOperationID: run.operationID, OperationStep: &second,
		OccurredAt: occurredAt, CreatedBy: run.actor.ID, Description: input.Description,
		Movements: []Movement{{AccountID: bank, AmountCents: input.AmountCents}, {AccountID: player.ID, AmountCents: input.AmountCents}},
	})
	return outcome, err
}
