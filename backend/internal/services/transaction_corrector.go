package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TransactionCorrector amends and reverses posted transactions through one set
// of routes, with a handler per transaction kind (spec 018). Session settlements, shared
// expenses and native top-ups have a handler. Every other kind is refused
// with not_correctable, so imported history, opening balances,
// withdrawals and asset purchases keep their own rules.
//
// It composes on top of SettlementService, SharedExpenseService and
// LedgerService: it locks, checks and orchestrates, and the ledger stays the
// only writer of entries.
type TransactionCorrector struct {
	ledger *LedgerService
}

// NewTransactionCorrector reads the ledger's notifier on every call, so it can
// be built before the server attaches the notification service.
func NewTransactionCorrector(ledger *LedgerService) *TransactionCorrector {
	return &TransactionCorrector{ledger: ledger}
}

func (c *TransactionCorrector) settlements() *SettlementService {
	return NewSettlementService(c.ledger)
}
func (c *TransactionCorrector) expenses() *SharedExpenseService {
	return NewSharedExpenseService(c.ledger, c.ledger.notifier)
}

const (
	CodeReasonRequired LedgerErrorCode = "reason_required"
	CodeNotCurrent     LedgerErrorCode = "not_current"
	CodeNotCorrectable LedgerErrorCode = "not_correctable"
	CodeNoChange       LedgerErrorCode = "no_change"
	CodeStalePreview   LedgerErrorCode = "stale_preview"
	// CodeRemovedMemberChanged refuses an amend that would leave a removed
	// member with a balance, which the removal rule forbids.
	CodeRemovedMemberChanged LedgerErrorCode = "removed_member_changed"
	// CodeFixedFieldChanged refuses a settlement amend that changes base hours
	// or shuttles per hour, which come from the recorded settlement (spec 018 §2).
	CodeFixedFieldChanged LedgerErrorCode = "fixed_field_changed"

	maxCorrectionReason = 1000
)

func errReasonRequired() *LedgerError {
	return newLedgerError(CodeReasonRequired, 400, "Enter a reason of 1 to 1,000 characters.")
}

func errNotCurrent() *LedgerError {
	return newLedgerError(CodeNotCurrent, 409, "This transaction was already amended or reversed. Refresh to see its current version.")
}

func errNotCorrectable(message string) *LedgerError {
	return newLedgerError(CodeNotCorrectable, 422, message)
}

func errNoChange() *LedgerError {
	return newLedgerError(CodeNoChange, 422, "Nothing has changed. Change a value before you save the amendment.")
}

func errStalePreview() *LedgerError {
	return newLedgerError(CodeStalePreview, 409, "The figures changed after the preview. Review the new preview before you save.")
}

func errFixedFieldChanged(field string) *LedgerError {
	return newLedgerError(CodeFixedFieldChanged, 422, field+" comes from the recorded settlement and cannot be amended.")
}

func errRemovedMemberChanged(name string) *LedgerError {
	return newLedgerError(CodeRemovedMemberChanged, 422, name+" has been removed. Reinstate them before changing their amount.")
}

// rejectRemovedMemberChanges refuses an amend that changes the amount of a
// member who has been removed. A removed member must hold a zero balance, so
// they may stay on an amended transaction only with the amount they had.
func rejectRemovedMemberChanges(tx *gorm.DB, changes []AmendChange) error {
	var ids []uuid.UUID
	for _, change := range changes {
		if change.changed() {
			ids = append(ids, change.UserID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var removed []models.User
	if err := tx.Where("id IN ? AND membership_status = ?", ids, models.MembershipRemoved).Order("id").Find(&removed).Error; err != nil {
		return err
	}
	if len(removed) > 0 {
		return errRemovedMemberChanged(removed[0].DisplayName())
	}
	return nil
}

func errTransactionNotFound() *LedgerError {
	return newLedgerError("not_found", 404, "Transaction not found.")
}

// normalizeCorrectionReason turns CRLF line breaks into LF and trims the ends.
func normalizeCorrectionReason(raw string) string {
	return strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
}

// validateCorrectionReason normalises a reason and refuses one that is empty,
// longer than 1,000 characters, or holds a control character other than a
// newline. A CRLF line break is stored as LF; a lone carriage return is refused.
func validateCorrectionReason(raw string) (string, error) {
	reason := normalizeCorrectionReason(raw)
	if reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > maxCorrectionReason {
		return "", errReasonRequired()
	}
	if strings.ContainsFunc(reason, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) {
		return "", newLedgerError(CodeReasonRequired, 400, "The reason contains characters that cannot be saved.")
	}
	return reason, nil
}

// ValidateCorrectionReason applies the amend and reverse reason rule for routes
// outside the corrector, such as the settlement reversal route.
func ValidateCorrectionReason(raw string) (string, error) { return validateCorrectionReason(raw) }

// reasonSuffix appends a reason to a notice body.
func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " Reason: " + reason
}

// --- API shapes ------------------------------------------------------------

// SettlementAmendInput is the settlement request's JSON shape. Nil rates and a
// nil line list fall back to the version being amended, never club defaults.
type SettlementAmendInput struct {
	PerHour         bool        `json:"per_hour"`
	ActualShuttles  *int        `json:"actual_shuttles"`
	ExpectedPreview string      `json:"expected_preview,omitempty"` // accepted and ignored
	BaseHours       *float64    `json:"base_hours"`
	BaseRateCents   *int64      `json:"base_rate_cents"`
	ExtraHours      *float64    `json:"extra_hours"`
	ExtraRateCents  *int64      `json:"extra_rate_cents"`
	ShuttlesPerHour *float64    `json:"shuttles_per_hour"`
	Lines           []LineInput `json:"lines"`
}

// SharedExpenseFields is the shared expense request's JSON shape without the
// submission fields.
type SharedExpenseFields struct {
	Description  string                     `json:"description"`
	OccurredOn   string                     `json:"occurred_on"`
	TotalCents   int64                      `json:"total_cents"`
	PayerUserID  *uuid.UUID                 `json:"payer_user_id"`
	SplitMethod  string                     `json:"split_method"`
	Participants []SharedExpenseParticipant `json:"participants"`
}

func (f SharedExpenseFields) input() SharedExpenseInput {
	return SharedExpenseInput{Description: f.Description, OccurredOn: f.OccurredOn, TotalCents: f.TotalCents,
		PayerUserID: f.PayerUserID, SplitMethod: f.SplitMethod, Participants: f.Participants}
}

func expenseFields(in SharedExpenseInput) SharedExpenseFields {
	participants := in.Participants
	if participants == nil {
		participants = []SharedExpenseParticipant{}
	}
	return SharedExpenseFields{Description: in.Description, OccurredOn: in.OccurredOn, TotalCents: in.TotalCents,
		PayerUserID: in.PayerUserID, SplitMethod: in.SplitMethod, Participants: participants}
}

// AmendSeed opens the amend form with the stored values of the version.
type AmendSeed struct {
	Kind          models.TransactionKind `json:"kind"`
	TransactionID uuid.UUID              `json:"transaction_id"`
	Actionable    bool                   `json:"actionable"`
	Settlement    *SettlementAmendSeed   `json:"settlement,omitempty"`
	Topup         *TopupAmendSeed        `json:"topup,omitempty"`
	Expense       *ExpenseAmendSeed      `json:"expense,omitempty"`
}

type SettlementAmendSeed struct {
	SessionID    uuid.UUID            `json:"session_id"`
	SessionTitle string               `json:"session_title"`
	SettlementID uuid.UUID            `json:"settlement_id"`
	Input        SettlementAmendInput `json:"input"`
}

type ExpenseAmendSeed struct {
	Input      SharedExpenseFields `json:"input"`
	FromLedger bool                `json:"from_ledger"`
}

// AmendRequest is the body of preview and confirm. The transaction kind selects its inputs.
type AmendRequest struct {
	Settlement          *SettlementAmendInput `json:"settlement,omitempty"`
	Topup               *TopupFields          `json:"topup,omitempty"`
	TopupReversal       bool                  `json:"topup_reversal,omitempty"`
	Expense             *SharedExpenseInput   `json:"expense,omitempty"`
	Reason              string                `json:"reason,omitempty"`
	RequestID           uuid.UUID             `json:"request_id"`
	ExpectedFingerprint string                `json:"expected_fingerprint,omitempty"`
}

// AmendChange is one member's amount on the old and new version. For a
// settlement the amount is their charge, guests included; for a shared expense
// it is their share, and the paid fields carry the payer's outlay.
type AmendChange struct {
	UserID       uuid.UUID `json:"user_id"`
	MemberName   string    `json:"member_name"`
	OldCents     int64     `json:"old_cents"`
	NewCents     int64     `json:"new_cents"`
	OldPaidCents int64     `json:"old_paid_cents"`
	NewPaidCents int64     `json:"new_paid_cents"`
}

func (c AmendChange) changed() bool {
	return c.OldCents != c.NewCents || c.OldPaidCents != c.NewPaidCents
}

type AmendAssets struct {
	BankCents         int64 `json:"bank_cents"`
	CourtCreditCents  int64 `json:"court_credit_cents"`
	ShuttleUnits      int   `json:"shuttle_units"`
	ShuttleValueCents int64 `json:"shuttle_value_cents"`
}

type AmendAssetChange struct {
	Before AmendAssets `json:"before"`
	After  AmendAssets `json:"after"`
}

// AmendPreview is what the form shows, and exactly what confirming will post.
type AmendPreview struct {
	Kind              models.TransactionKind `json:"kind"`
	TransactionID     uuid.UUID              `json:"transaction_id"`
	Fingerprint       string                 `json:"fingerprint"`
	Title             string                 `json:"title"`
	OldTotalCents     int64                  `json:"old_total_cents"`
	NewTotalCents     int64                  `json:"new_total_cents"`
	Changes           []AmendChange          `json:"changes"`
	Assets            AmendAssetChange       `json:"assets"`
	SettlementPreview *SettlementPreview     `json:"settlement_preview,omitempty"`
	TopupBalances     []TopupBalanceEffect   `json:"topup_balances,omitempty"`
	ExpensePreview    *SharedExpensePreview  `json:"expense_preview,omitempty"`
}

// AmendResult is the confirmed amend: the reversal of the old version and the
// replacement that now stands.
type AmendResult struct {
	Replacement models.Transaction `json:"replacement"`
	Reversal    models.Transaction `json:"reversal"`
}

// amendRun carries what one amend run needs beyond its inputs.
type amendRun struct {
	actor       *models.User
	reason      string
	operationID *uuid.UUID
	preview     bool // roll back afterwards and queue no notices
}

type amendOutcome struct {
	preview     AmendPreview
	replacement *models.Transaction
	reversal    *models.Transaction
}

// --- entry points ----------------------------------------------------------

// loadCorrectable reads a transaction's immutable identity and refuses kinds
// that have no handler.
func loadCorrectable(id uuid.UUID) (*models.Transaction, error) {
	var txn models.Transaction
	if err := database.DB.First(&txn, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errTransactionNotFound()
		}
		return nil, err
	}
	switch txn.Kind {
	case models.TxnSessionSettlement, models.TxnSharedExpense, models.TxnPlayerTopup:
		return &txn, nil
	case models.TxnReversal:
		return nil, errNotCorrectable("A reversal cannot be amended or reversed.")
	default:
		return nil, errNotCorrectable("Only session settlements, shared expenses and native top-ups can be amended or reversed here.")
	}
}

// isReversed reports whether anything reverses a transaction.
func isReversed(db *gorm.DB, id uuid.UUID) (bool, error) {
	var n int64
	err := db.Model(&models.Transaction{}).Where("reverses_transaction_id = ?", id).Count(&n).Error
	return n > 0, err
}

// Seed returns the amend form's starting values for a version.
func (c *TransactionCorrector) Seed(id uuid.UUID) (*AmendSeed, error) {
	txn, err := loadCorrectable(id)
	if err != nil {
		return nil, err
	}
	reversed, err := isReversed(database.DB, id)
	if err != nil {
		return nil, err
	}
	seed := &AmendSeed{Kind: txn.Kind, TransactionID: txn.ID, Actionable: !reversed}
	switch txn.Kind {
	case models.TxnSessionSettlement:
		var settlement models.Settlement
		if err := database.DB.Preload("Lines", orderChargeLines).Where("transaction_id = ?", id).First(&settlement).Error; err != nil {
			return nil, err
		}
		var session models.Session
		if err := database.DB.First(&session, "id = ?", settlement.SessionID).Error; err != nil {
			return nil, err
		}
		if !settlement.IsLive() || session.Status == models.SessionStatusCancelled {
			seed.Actionable = false
		}
		if imported, err := importedSessionRecordID(database.DB, session.ID); err != nil {
			return nil, err
		} else if imported != uuid.Nil {
			seed.Actionable = false
		}
		seed.Settlement = &SettlementAmendSeed{SessionID: session.ID, SessionTitle: session.Title, SettlementID: settlement.ID, Input: settlementSeedInput(&settlement)}
	case models.TxnPlayerTopup:
		input, err := loadTopup(database.DB, txn)
		if err != nil {
			return nil, err
		}
		names, err := displayNames(database.DB, []uuid.UUID{input.UserID})
		if err != nil {
			return nil, err
		}
		seed.Topup = &TopupAmendSeed{Input: input, MemberName: names[input.UserID]}
	case models.TxnSharedExpense:
		version, err := loadExpenseVersion(database.DB, txn)
		if err != nil {
			return nil, err
		}
		seed.Expense = &ExpenseAmendSeed{Input: expenseFields(version.input), FromLedger: version.fromLedger}
	}
	return seed, nil
}

// Preview runs the whole amend inside a transaction that is always rolled
// back, so the figures shown are computed by exactly the code that will post
// them, against the same state.
func (c *TransactionCorrector) Preview(id uuid.UUID, req AmendRequest, actor *models.User) (*AmendPreview, error) {
	txn, err := loadCorrectable(id)
	if err != nil {
		return nil, err
	}
	reason := normalizeCorrectionReason(req.Reason)
	var outcome *amendOutcome
	errRollback := errors.New("preview rolled back")
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockFinancialTransactions(tx); err != nil {
			return err
		}
		if err := requireMoneyActor(tx, actor.ID); err != nil {
			return err
		}
		if req.TopupReversal {
			if txn.Kind != models.TxnPlayerTopup || req.Topup != nil || req.Expense != nil || req.Settlement != nil {
				return moneyInputError("Select a native top-up to review its reversal.")
			}
			preview, err := c.topupReviewWithin(tx, txn.ID, nil, false)
			if err != nil {
				return err
			}
			outcome = &amendOutcome{preview: *preview}
			return errRollback
		}
		var err error
		outcome, err = c.amendWithin(tx, txn, req, amendRun{actor: actor, reason: reason, preview: true})
		if err != nil {
			return err
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		return nil, err
	}
	return &outcome.preview, nil
}

// Amend posts the reviewed amend through the money-operation runner, so a retry
// with the same request ID and contents returns the first result.
func (c *TransactionCorrector) Amend(id uuid.UUID, req AmendRequest, actor *models.User) (*AmendResult, error) {
	reason, err := validateCorrectionReason(req.Reason)
	if err != nil {
		return nil, err
	}
	txn, err := loadCorrectable(id)
	if err != nil {
		return nil, err
	}
	if len(req.ExpectedFingerprint) != 64 {
		return nil, errStalePreview()
	}
	proposed, members, err := c.amendSubmission(txn, req)
	if err != nil {
		return nil, err
	}
	target := txn.ID
	result, err := runMoneyOperation(moneyOperationRequest{
		RequestID: req.RequestID, ActorID: actor.ID, Action: models.MoneyOperationAmendTransaction,
		TargetTransactionID: &target, Reason: reason, Proposed: proposed,
		ExpectedPreview: req.ExpectedFingerprint, MemberIDs: members,
	}, func(tx *gorm.DB, operationID uuid.UUID, _ moneyOperationRequest) (moneyOperationResult, error) {
		outcome, err := c.amendWithin(tx, txn, req, amendRun{actor: actor, reason: reason, operationID: &operationID})
		if err != nil {
			return moneyOperationResult{}, err
		}
		if outcome.preview.Fingerprint != req.ExpectedFingerprint {
			return moneyOperationResult{}, errStalePreview()
		}
		body, err := json.Marshal(AmendResult{Replacement: *outcome.replacement, Reversal: *outcome.reversal})
		if err != nil {
			return moneyOperationResult{}, err
		}
		return moneyOperationResult{Status: 201, Body: body}, nil
	})
	if err != nil {
		return nil, err
	}
	var out AmendResult
	if err := json.Unmarshal(result.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Reverse undoes the current version of a settlement or shared expense with its
// exact inverse. A settlement goes through the settlement reversal path, which
// also leaves the session awaiting settlement.
func (c *TransactionCorrector) Reverse(id uuid.UUID, rawReason string, requestID uuid.UUID, actor *models.User, reviewedFingerprint ...string) (*models.Transaction, error) {
	reason, err := validateCorrectionReason(rawReason)
	if err != nil {
		return nil, err
	}
	txn, err := loadCorrectable(id)
	if err != nil {
		return nil, err
	}
	// The top-up review binds bank and member balances. For older correction
	// flows, the exact inverse itself is fixed by the immutable original.
	digest := sha256.Sum256([]byte("reverse-transaction:v1\n" + txn.ID.String()))
	expected := hex.EncodeToString(digest[:])
	if txn.Kind == models.TxnPlayerTopup {
		if len(reviewedFingerprint) != 1 || len(reviewedFingerprint[0]) != 64 {
			return nil, errStalePreview()
		}
		expected = reviewedFingerprint[0]
	}
	proposed, err := json.Marshal(map[string]string{"transaction_id": txn.ID.String()})
	if err != nil {
		return nil, err
	}
	// Every member the original moved is SHARE-locked, so nobody can remove one
	// while the reversal hands their money back.
	members, err := transactionMemberIDs(database.DB, txn.ID)
	if err != nil {
		return nil, err
	}
	target := txn.ID
	result, err := runMoneyOperation(moneyOperationRequest{
		RequestID: requestID, ActorID: actor.ID, Action: models.MoneyOperationReverseTransaction,
		TargetTransactionID: &target, Reason: reason, Proposed: proposed,
		ExpectedPreview: expected, MemberIDs: members,
	}, func(tx *gorm.DB, operationID uuid.UUID, _ moneyOperationRequest) (moneyOperationResult, error) {
		step := int16(0)
		opts := reversalOptions{Description: "Reversal of " + txn.Description, Reason: reason, MoneyOperationID: &operationID, OperationStep: &step}
		var reversal *models.Transaction
		var err error
		switch txn.Kind {
		case models.TxnSessionSettlement:
			var settlement models.Settlement
			if err := tx.Where("transaction_id = ?", txn.ID).First(&settlement).Error; err != nil {
				return moneyOperationResult{}, err
			}
			reversal, err = c.settlements().reverseSettlementWithin(tx, settlement.SessionID, settlement.ID, actor.ID, opts)
		case models.TxnPlayerTopup:
			var preview *AmendPreview
			preview, err = c.topupReviewWithin(tx, txn.ID, nil, false)
			if err != nil {
				return moneyOperationResult{}, err
			}
			if preview.Fingerprint != expected {
				return moneyOperationResult{}, errStalePreview()
			}
			reversal, err = c.ledger.reverseTransactionWithin(tx, txn.ID, actor.ID, opts)
		default:
			reversal, err = c.ledger.reverseTransactionWithin(tx, txn.ID, actor.ID, opts)
		}
		if err != nil {
			var ledgerErr *LedgerError
			if errors.As(err, &ledgerErr) && ledgerErr.Code == CodeTransactionAlreadyReverse {
				return moneyOperationResult{}, errNotCurrent()
			}
			return moneyOperationResult{}, err
		}
		body, err := json.Marshal(reversal)
		if err != nil {
			return moneyOperationResult{}, err
		}
		return moneyOperationResult{Status: 201, Body: body}, nil
	})
	if err != nil {
		return nil, err
	}
	var reversal models.Transaction
	if err := json.Unmarshal(result.Body, &reversal); err != nil {
		return nil, err
	}
	return &reversal, nil
}

// amendSubmission gives the runner the contents one request ID is bound to, and
// every member to SHARE-lock: those on the original and those on the request.
// The runner's canonical payload holds integers only, so hours travel as text.
func (c *TransactionCorrector) amendSubmission(txn *models.Transaction, req AmendRequest) (json.RawMessage, []uuid.UUID, error) {
	var members []uuid.UUID
	payload := map[string]any{"kind": string(txn.Kind)}
	switch txn.Kind {
	case models.TxnSessionSettlement:
		if req.Settlement == nil {
			return nil, nil, ErrNotSettleable("Send the amended settlement.")
		}
		var lines []models.ChargeLine
		if err := database.DB.Table("charge_lines").Select("charge_lines.user_id").
			Joins("JOIN settlements ON settlements.id = charge_lines.settlement_id").
			Where("settlements.transaction_id = ?", txn.ID).Find(&lines).Error; err != nil {
			return nil, nil, err
		}
		for _, line := range lines {
			members = append(members, line.UserID)
		}
		in := req.Settlement
		lineValues := make([]map[string]any, 0, len(in.Lines))
		for _, line := range in.Lines {
			members = append(members, line.UserID)
			hours := make([]any, 0, len(line.HoursPlayed))
			for _, h := range line.HoursPlayed {
				hours = append(hours, h)
			}
			value := map[string]any{"user_id": line.UserID.String(), "guest_name": line.GuestName,
				"in_base": line.InBase, "in_extra": line.InExtra, "comped": line.Comped}
			if line.HoursPlayed != nil {
				value["hours_played"] = hours
			}
			lineValues = append(lineValues, value)
		}
		settlement := map[string]any{
			"per_hour": in.PerHour, "actual_shuttles": in.ActualShuttles,
			"base_hours": floatText(in.BaseHours), "base_rate_cents": in.BaseRateCents,
			"extra_hours": floatText(in.ExtraHours), "extra_rate_cents": in.ExtraRateCents,
			"shuttles_per_hour": floatText(in.ShuttlesPerHour),
		}
		if in.Lines != nil {
			settlement["lines"] = lineValues
		}
		payload["settlement"] = settlement
	case models.TxnPlayerTopup:
		if req.Topup == nil || req.TopupReversal || req.Expense != nil || req.Settlement != nil {
			return nil, nil, moneyInputError("Send the corrected top-up.")
		}
		original, err := transactionMemberIDs(database.DB, txn.ID)
		if err != nil {
			return nil, nil, err
		}
		members = append(original, req.Topup.UserID)
		payload["topup"] = req.Topup
	case models.TxnSharedExpense:
		if req.Expense == nil {
			return nil, nil, ErrNotSettleable("Send the amended expense.")
		}
		if len(req.Expense.Participants) > maxSharedExpenseMembers {
			return nil, nil, ErrNotSettleable("Choose between 1 and 100 members to split with.")
		}
		if _, err := sharedExpenseDescription(req.Expense.Description); err != nil {
			return nil, nil, err
		}
		proposed, ids, err := sharedExpenseSubmission(*req.Expense)
		if err != nil {
			return nil, nil, err
		}
		members = append(members, ids...)
		original, err := transactionMemberIDs(database.DB, txn.ID)
		if err != nil {
			return nil, nil, err
		}
		members = append(members, original...)
		payload["expense"] = proposed
	}
	raw, err := json.Marshal(payload)
	return raw, members, err
}

// transactionMemberIDs lists the members whose accounts a transaction moved.
// Entries are append-only, so reading them before the lock is safe.
func transactionMemberIDs(db *gorm.DB, transactionID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := db.Raw(`SELECT DISTINCT a.user_id FROM ledger_entries e JOIN accounts a ON a.id = e.account_id
		WHERE e.transaction_id = ? AND a.user_id IS NOT NULL ORDER BY a.user_id`, transactionID).Scan(&ids).Error
	return ids, err
}

func floatText(v *float64) any {
	if v == nil {
		return nil
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// amendWithin dispatches to the kind's handler. The caller holds the financial
// table lock.
func (c *TransactionCorrector) amendWithin(tx *gorm.DB, txn *models.Transaction, req AmendRequest, run amendRun) (*amendOutcome, error) {
	switch txn.Kind {
	case models.TxnSessionSettlement:
		if req.Settlement == nil {
			return nil, ErrNotSettleable("Send the amended settlement.")
		}
		return c.amendSettlementWithin(tx, txn.ID, *req.Settlement, run)
	case models.TxnPlayerTopup:
		if req.Topup == nil || req.TopupReversal || req.Expense != nil || req.Settlement != nil {
			return nil, moneyInputError("Send the corrected top-up.")
		}
		return c.amendTopupWithin(tx, txn, *req.Topup, run)
	case models.TxnSharedExpense:
		if req.Expense == nil {
			return nil, ErrNotSettleable("Send the amended expense.")
		}
		return c.amendExpenseWithin(tx, txn.ID, *req.Expense, run)
	}
	return nil, errNotCorrectable("Only session settlements, shared expenses and native top-ups can be amended.")
}

// --- shared helpers -----------------------------------------------------------

func assetsWithin(tx *gorm.DB, ledger *LedgerService) (AmendAssets, error) {
	bank, err := ledger.BalanceOfKind(tx, models.AccountKindBank)
	if err != nil {
		return AmendAssets{}, err
	}
	court, err := ledger.BalanceOfKind(tx, models.AccountKindCourtCredit)
	if err != nil {
		return AmendAssets{}, err
	}
	stock, err := ledger.StockPosition(tx)
	if err != nil {
		return AmendAssets{}, err
	}
	return AmendAssets{BankCents: bank, CourtCreditCents: court, ShuttleUnits: stock.Units, ShuttleValueCents: stock.ValueCents}, nil
}

// lockAmendAccounts locks the club accounts and every listed member's account in
// the ledger's global id order before the reversal posts, so the reversal and
// the replacement never take account locks out of order.
func lockAmendAccounts(tx *gorm.DB, userIDs []uuid.UUID) error {
	if len(userIDs) == 0 {
		userIDs = []uuid.UUID{uuid.Nil}
	}
	var accounts []models.Account
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("kind != ? OR user_id IN ?", models.AccountKindPlayer, userIDs).
		Order("id").Find(&accounts).Error
}

// buildAmendChanges pairs each member's old and new amounts, names them, and
// orders them by name.
func buildAmendChanges(db *gorm.DB, oldAmounts, newAmounts, oldPaid, newPaid map[uuid.UUID]int64) ([]AmendChange, error) {
	ids := map[uuid.UUID]bool{}
	for _, m := range []map[uuid.UUID]int64{oldAmounts, newAmounts, oldPaid, newPaid} {
		for id := range m {
			ids[id] = true
		}
	}
	list := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	names, err := displayNames(db, list)
	if err != nil {
		return nil, err
	}
	changes := make([]AmendChange, 0, len(list))
	for _, id := range list {
		changes = append(changes, AmendChange{UserID: id, MemberName: names[id], OldCents: oldAmounts[id], NewCents: newAmounts[id], OldPaidCents: oldPaid[id], NewPaidCents: newPaid[id]})
	}
	sortChanges(changes)
	return changes, nil
}

func sortChanges(changes []AmendChange) {
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].MemberName != changes[j].MemberName {
			return changes[i].MemberName < changes[j].MemberName
		}
		return changes[i].UserID.String() < changes[j].UserID.String()
	})
}

func displayNames(db *gorm.DB, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	names := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return names, nil
	}
	var users []models.User
	if err := db.Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, u := range users {
		names[u.ID] = u.DisplayName()
	}
	return names, nil
}

// amendFingerprint binds the reviewed amend to the version it replaces, the new
// inputs and the resulting amounts. It is a concurrency token, not an
// authorization token; routes enforce access.
func amendFingerprint(originalID uuid.UUID, kind models.TransactionKind, input any, kindFingerprint string, p *AmendPreview) string {
	type change struct {
		ID                         uuid.UUID
		Old, New, OldPaid, NewPaid int64
	}
	changes := make([]change, len(p.Changes))
	for i, ch := range p.Changes {
		changes[i] = change{ch.UserID, ch.OldCents, ch.NewCents, ch.OldPaidCents, ch.NewPaidCents}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].ID.String() < changes[j].ID.String() })
	// Only the asset figures the kind moves belong in the token. A settlement's
	// shuttle value depends on the bag, so a shuttle purchase or another
	// settlement makes its preview stale. A shared expense moves only the bank,
	// and by an amount its inputs fix, so unrelated activity must not.
	var stockAfter *[2]int64
	if kind == models.TxnSessionSettlement {
		stockAfter = &[2]int64{int64(p.Assets.After.ShuttleUnits), p.Assets.After.ShuttleValueCents}
	}
	data, _ := json.Marshal(struct {
		Version    string
		Original   uuid.UUID
		Kind       models.TransactionKind
		Input      any
		Kind2      string
		Totals     [2]int64
		Changes    []change
		StockAfter *[2]int64 `json:",omitempty"`
	}{"transaction-amend:v1", originalID, kind, input, kindFingerprint, [2]int64{p.OldTotalCents, p.NewTotalCents}, changes, stockAfter})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// queueAmendedWithin tells each member whose amount changed what it was, what
// it is now, their balance and why. Members whose amount did not change hear
// nothing. keyPrefix is the replacement's receipt prefix, so amending the
// replacement again suppresses these notices if they have not gone out.
func queueAmendedWithin(tx *gorm.DB, queue BalanceNotifier, title, reason, keyPrefix string, changes []AmendChange, data map[string]string) error {
	if queue == nil {
		queue = &NotificationService{disabled: true}
	}
	ordered := append([]AmendChange(nil), changes...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].UserID.String() < ordered[j].UserID.String() })
	for _, change := range ordered {
		if !change.changed() {
			continue
		}
		balance, err := balanceWithin(tx, change.UserID)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		body := fmt.Sprintf("Your share %s → %s.", formatCents(change.OldCents), formatCents(change.NewCents))
		if change.OldPaidCents != change.NewPaidCents {
			body += fmt.Sprintf(" Paid %s → %s.", formatCents(change.OldPaidCents), formatCents(change.NewPaidCents))
		}
		body += fmt.Sprintf(" Balance %s.", formatCents(balance)) + reasonSuffix(reason)
		values := map[string]string{
			"type": string(models.NotificationTransactionAmended), "source": "transaction_amended",
			"old_cents": strconv.FormatInt(change.OldCents, 10), "new_cents": strconv.FormatInt(change.NewCents, 10),
			"balance_after_cents": strconv.FormatInt(balance, 10), "balance_band": BalanceNotificationBand(balance),
			"checked_at": now.Format(time.RFC3339Nano),
		}
		for k, v := range data {
			values[k] = v
		}
		notification := models.Notification{UserID: change.UserID, NotificationType: models.NotificationTransactionAmended,
			Title: title + " amended", Body: body, Data: mustNotificationJSON(values)}
		if _, err := queue.QueueNotificationWithin(tx, &notification, keyPrefix+"amended:"+change.UserID.String(), now, now.Add(24*time.Hour)); err != nil {
			return err
		}
	}
	return nil
}
