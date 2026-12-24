package services

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// expenseVersion is one shared expense transaction read back as shares. The
// ledger alone cannot give a paying member's own share (they have one net
// entry), so the shares are rebuilt from the inputs the money operation stored
// and checked against the entries. When the inputs are missing or disagree,
// the version falls back to the ledger as an exact split, with a paying member
// treated as not participating: that reproduces every entry exactly.
type expenseVersion struct {
	input      SharedExpenseInput
	fromLedger bool
	shares     map[uuid.UUID]int64 // what each participant owes
	paid       map[uuid.UUID]int64 // the paying member's outlay
	net        map[uuid.UUID]int64 // each member's ledger movement
	bankPaid   bool
	total      int64
}

// expenseEntry is one ledger leg of a shared expense.
type expenseEntry struct {
	TransactionID uuid.UUID
	UserID        *uuid.UUID
	Kind          models.AccountKind
	AmountCents   int64
}

func loadExpenseEntries(db *gorm.DB, ids []uuid.UUID) (map[uuid.UUID][]expenseEntry, error) {
	out := map[uuid.UUID][]expenseEntry{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []expenseEntry
	if err := db.Raw(`SELECT e.transaction_id, a.user_id, a.kind, e.amount_cents
		FROM ledger_entries e JOIN accounts a ON a.id = e.account_id
		WHERE e.transaction_id IN ? ORDER BY e.created_at, e.id`, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.TransactionID] = append(out[row.TransactionID], row)
	}
	return out, nil
}

func loadMoneyOperations(db *gorm.DB, txns []models.Transaction) (map[uuid.UUID]*models.MoneyOperation, error) {
	out := map[uuid.UUID]*models.MoneyOperation{}
	var ids []uuid.UUID
	for _, t := range txns {
		if t.MoneyOperationID != nil {
			ids = append(ids, *t.MoneyOperationID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	var ops []models.MoneyOperation
	if err := db.Where("id IN ?", ids).Find(&ops).Error; err != nil {
		return nil, err
	}
	for i := range ops {
		out[ops[i].ID] = &ops[i]
	}
	return out, nil
}

// loadExpenseVersion reads one shared expense transaction as shares.
func loadExpenseVersion(db *gorm.DB, txn *models.Transaction) (*expenseVersion, error) {
	entries, err := loadExpenseEntries(db, []uuid.UUID{txn.ID})
	if err != nil {
		return nil, err
	}
	ops, err := loadMoneyOperations(db, []models.Transaction{*txn})
	if err != nil {
		return nil, err
	}
	var op *models.MoneyOperation
	if txn.MoneyOperationID != nil {
		op = ops[*txn.MoneyOperationID]
	}
	return buildExpenseVersion(txn, entries[txn.ID], op), nil
}

// storedExpenseInput reads the inputs a money operation stored for a shared
// expense: the submission itself for a new expense, or its "expense" member
// for an amend.
func storedExpenseInput(op *models.MoneyOperation) (*SharedExpenseInput, bool) {
	if op == nil {
		return nil, false
	}
	var envelope struct {
		Proposed json.RawMessage `json:"proposed"`
	}
	if err := json.Unmarshal([]byte(op.CanonicalPayload), &envelope); err != nil || len(envelope.Proposed) == 0 {
		return nil, false
	}
	raw := envelope.Proposed
	switch op.Action {
	case models.MoneyOperationCreateSharedExpense:
	case models.MoneyOperationAmendTransaction:
		var wrapped struct {
			Expense json.RawMessage `json:"expense"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil || len(wrapped.Expense) == 0 {
			return nil, false
		}
		raw = wrapped.Expense
	default:
		return nil, false
	}
	var in SharedExpenseInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, false
	}
	in.RequestID, in.ExpectedPreview = uuid.Nil, ""
	in.Description = strings.TrimSpace(in.Description)
	sort.SliceStable(in.Participants, func(i, j int) bool { return in.Participants[i].UserID.String() < in.Participants[j].UserID.String() })
	return &in, true
}

func buildExpenseVersion(txn *models.Transaction, entries []expenseEntry, op *models.MoneyOperation) *expenseVersion {
	net := map[uuid.UUID]int64{}
	var bank int64
	for _, e := range entries {
		switch {
		case e.Kind == models.AccountKindBank:
			bank += e.AmountCents
		case e.UserID != nil:
			net[*e.UserID] += e.AmountCents
		}
	}
	if in, ok := storedExpenseInput(op); ok {
		if v := rebuildExpenseVersion(*in, net, bank); v != nil {
			return v
		}
	}

	// Fall back to the ledger as an exact split.
	bankEntry := bank != 0
	v := &expenseVersion{fromLedger: true, shares: map[uuid.UUID]int64{}, paid: map[uuid.UUID]int64{}, net: net, bankPaid: bankEntry}
	var payer *uuid.UUID
	ids := make([]uuid.UUID, 0, len(net))
	for id := range net {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	participants := []SharedExpenseParticipant{}
	for _, id := range ids {
		amount := net[id]
		switch {
		case amount < 0:
			share := -amount
			v.shares[id] = share
			v.total += share
			participants = append(participants, SharedExpenseParticipant{UserID: id, AmountCents: &share})
		case amount > 0 && !bankEntry && payer == nil:
			id := id
			payer = &id
		}
	}
	if payer != nil {
		v.paid[*payer] = v.total
	}
	v.input = SharedExpenseInput{
		Description: txn.Description, OccurredOn: txn.OccurredAt.In(utils.SydneyLocation).Format("2006-01-02"),
		TotalCents: v.total, PayerUserID: payer, SplitMethod: SplitExact, Participants: participants,
	}
	return v
}

// rebuildExpenseVersion recomputes shares from stored inputs and returns nil
// unless they reproduce the ledger entries exactly.
func rebuildExpenseVersion(in SharedExpenseInput, net map[uuid.UUID]int64, bank int64) *expenseVersion {
	ids := make([]uuid.UUID, len(in.Participants))
	for i, p := range in.Participants {
		ids[i] = p.UserID
	}
	shares, err := sharedExpenseShares(in.SplitMethod, in.TotalCents, in.Participants, ids, sharedExpenseSeed(in.OccurredOn, in.Description, in.TotalCents))
	if err != nil {
		return nil
	}
	expected := map[uuid.UUID]int64{}
	for id, share := range shares {
		expected[id] -= share
	}
	paid := map[uuid.UUID]int64{}
	if in.PayerUserID != nil {
		expected[*in.PayerUserID] += in.TotalCents
		paid[*in.PayerUserID] = in.TotalCents
		if bank != 0 {
			return nil
		}
	} else if bank != -in.TotalCents {
		return nil
	}
	for id, amount := range expected {
		if net[id] != amount {
			return nil
		}
	}
	for id, amount := range net {
		if expected[id] != amount {
			return nil
		}
	}
	return &expenseVersion{input: in, shares: shares, paid: paid, net: net, bankPaid: in.PayerUserID == nil, total: in.TotalCents}
}

// members lists everyone on the version: participants, the payer and anyone
// the ledger moved.
func (v *expenseVersion) members() map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for _, m := range []map[uuid.UUID]int64{v.shares, v.paid, v.net} {
		for id := range m {
			out[id] = true
		}
	}
	if v.input.PayerUserID != nil {
		out[*v.input.PayerUserID] = true
	}
	return out
}

// amendExpenseWithin reverses a shared expense and posts its replacement in the
// caller's transaction.
func (c *TransactionCorrector) amendExpenseWithin(tx *gorm.DB, transactionID uuid.UUID, in SharedExpenseInput, run amendRun) (*amendOutcome, error) {
	var original models.Transaction
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&original, "id = ?", transactionID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errTransactionNotFound()
		}
		return nil, err
	}
	if original.Kind != models.TxnSharedExpense {
		return nil, errNotCorrectable("Only shared expenses can be amended here.")
	}
	reversed, err := isReversed(tx, original.ID)
	if err != nil {
		return nil, err
	}
	if reversed {
		return nil, errNotCurrent()
	}
	version, err := loadExpenseVersion(tx, &original)
	if err != nil {
		return nil, err
	}

	proposed, _, err := sharedExpenseSubmission(in)
	if err != nil {
		return nil, err
	}
	stored, _, err := sharedExpenseSubmission(version.input)
	if err != nil {
		return nil, err
	}
	if string(proposed) == string(stored) {
		return nil, errNoChange()
	}

	originalMembers := version.members()
	expenses := c.expenses()
	plan, err := expenses.planWith(tx, in, run.actor, sharedExpensePlanOptions{originalMembers: originalMembers, originalDate: version.input.OccurredOn})
	if err != nil {
		return nil, err
	}
	users := make([]uuid.UUID, 0, len(originalMembers)+len(plan.lines))
	for id := range originalMembers {
		users = append(users, id)
	}
	for _, line := range plan.lines {
		users = append(users, line.UserID)
	}
	if err := lockAmendAccounts(tx, users); err != nil {
		return nil, err
	}
	before, err := assetsWithin(tx, c.ledger)
	if err != nil {
		return nil, err
	}

	opts := reversalOptions{Description: "Amendment of " + original.Description, Reason: run.reason, MoneyOperationID: run.operationID, Amend: true}
	var replacementStep *int16
	if run.operationID != nil {
		zero, one := int16(0), int16(1)
		opts.OperationStep, replacementStep = &zero, &one
	}
	reversal, err := c.ledger.reverseTransactionWithin(tx, original.ID, run.actor.ID, opts)
	if err != nil {
		return nil, err
	}
	movements, err := expenses.movements(tx, plan)
	if err != nil {
		return nil, err
	}
	occurredAt := original.OccurredAt
	if plan.input.OccurredOn != version.input.OccurredOn {
		occurredAt = plan.occurredAt
	}
	replacement, err := c.ledger.PostWithin(tx, PostInput{
		Kind: models.TxnSharedExpense, CorrectsTransactionID: &original.ID, CorrectionReason: run.reason,
		MoneyOperationID: run.operationID, OperationStep: replacementStep,
		Description: plan.input.Description, OccurredAt: occurredAt, CreatedBy: run.actor.ID, Movements: movements,
	})
	if err != nil {
		return nil, err
	}
	after, err := assetsWithin(tx, c.ledger)
	if err != nil {
		return nil, err
	}

	newShares, newPaid := map[uuid.UUID]int64{}, map[uuid.UUID]int64{}
	for _, line := range plan.lines {
		newShares[line.UserID] = line.ShareCents
	}
	if plan.input.PayerUserID != nil {
		newPaid[*plan.input.PayerUserID] = plan.input.TotalCents
	}
	changes, err := buildAmendChanges(tx, version.shares, newShares, version.paid, newPaid)
	if err != nil {
		return nil, err
	}
	if err := rejectRemovedMemberChanges(tx, changes); err != nil {
		return nil, err
	}
	preview := AmendPreview{
		Kind: models.TxnSharedExpense, TransactionID: original.ID, Title: original.Description,
		OldTotalCents: version.total, NewTotalCents: plan.input.TotalCents, Changes: changes,
		Assets:         AmendAssetChange{Before: before, After: after},
		ExpensePreview: &SharedExpensePreview{Input: plan.input, PayerName: plan.payerName, Lines: plan.lines, Fingerprint: plan.fingerprint},
	}
	preview.Fingerprint = amendFingerprint(original.ID, original.Kind, plan.input, plan.fingerprint, &preview)

	if !run.preview {
		data := map[string]string{
			"transaction_id": original.ID.String(), "replacement_transaction_id": replacement.ID.String(),
			"destination_path": "/money",
		}
		if err := queueAmendedWithin(tx, c.ledger.notifier, original.Description, run.reason, sharedExpenseReceiptKey(replacement.ID), changes, data); err != nil {
			return nil, err
		}
	}
	return &amendOutcome{preview: preview, replacement: replacement, reversal: reversal}, nil
}
