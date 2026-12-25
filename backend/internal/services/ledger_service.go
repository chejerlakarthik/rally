package services

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services/money"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LedgerService is the only thing in this codebase that writes ledger entries.
//
// That is the point. Constitution Principle VII requires the club-position
// identity to hold after every write, and an invariant is only as strong as the
// narrowest gate it can be enforced at. One writer means one place to audit, and
// one place where a movement that does not balance is refused.
type LedgerService struct{ notifier BalanceNotifier }

func NewLedgerService() *LedgerService { return &LedgerService{} }

// Movement is one account's part of a proposed transaction. Amounts carry the
// sign the account itself reads: a player gaining credit is positive, an asset
// being drawn down is negative.
type Movement struct {
	AccountID   uuid.UUID
	AmountCents int64
	Units       *int // shuttle count; set only for the shuttle stock account
}

// PostInput describes a transaction to write.
type PostInput struct {
	Kind                  models.TransactionKind
	SessionID             *uuid.UUID
	ReversesTransactionID *uuid.UUID
	CorrectsTransactionID *uuid.UUID
	CorrectionReason      string
	MoneyOperationID      *uuid.UUID
	OperationStep         *int16
	Description           string
	OccurredAt            time.Time
	CreatedBy             uuid.UUID
	Movements             []Movement
}

// PlayerBalance pairs a member with what they currently hold.
type PlayerBalance struct {
	UserID         uuid.UUID `json:"user_id"`
	Name           string    `json:"name"`
	ProfilePicture string    `json:"profile_picture,omitempty"`
	BalanceCents   int64     `json:"balance_cents"`
}

// Post writes a transaction and its entries in one database transaction,
// refusing anything that would break the club-position identity.
func (s *LedgerService) Post(input PostInput) (*models.Transaction, error) {
	var txn *models.Transaction
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockFinancialTransactions(tx); err != nil {
			return err
		}
		var err error
		txn, err = s.PostWithin(tx, input)
		return err
	})
	if err != nil {
		return nil, err
	}
	return txn, nil
}

// PostWithin writes into a caller-supplied transaction, so that settlement can
// lock a session, create its own rows, and move money as a single atomic act.
//
// Accounts are locked FOR UPDATE in id order. The order matters: two settlements
// touching overlapping accounts would otherwise be free to grab them in
// opposite orders and deadlock.
func (s *LedgerService) PostWithin(tx *gorm.DB, input PostInput) (*models.Transaction, error) {
	if len(input.Movements) == 0 {
		return nil, errors.New("ledger: refusing to post a transaction that moves nothing")
	}
	if input.OccurredAt.IsZero() {
		input.OccurredAt = utils.NowInSydney()
	}

	// Defensive for callers that do not prelock application rows. Orchestration
	// entry points must still acquire this before their session/original locks.
	if err := lockFinancialTransactions(tx); err != nil {
		return nil, err
	}
	if err := lockAccounts(tx, input.Movements); err != nil {
		return nil, err
	}

	txn := models.Transaction{
		Kind:                  input.Kind,
		SessionID:             input.SessionID,
		ReversesTransactionID: input.ReversesTransactionID,
		CorrectsTransactionID: input.CorrectsTransactionID,
		CorrectionReason:      input.CorrectionReason,
		MoneyOperationID:      input.MoneyOperationID,
		OperationStep:         input.OperationStep,
		Description:           input.Description,
		OccurredAt:            input.OccurredAt,
		CreatedBy:             input.CreatedBy,
	}
	if err := tx.Create(&txn).Error; err != nil {
		return nil, err
	}

	for _, m := range input.Movements {
		entry := models.LedgerEntry{
			TransactionID: txn.ID,
			AccountID:     m.AccountID,
			AmountCents:   m.AmountCents,
			Units:         m.Units,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return nil, err
		}
	}

	// The gate. If the books do not balance we return an error, which rolls the
	// whole transaction back — so a violated invariant cannot be persisted, only
	// refused.
	residual, err := clubPositionResidual(tx)
	if err != nil {
		return nil, err
	}
	if residual != 0 {
		return nil, ErrInvariantViolated(residual)
	}

	return &txn, nil
}

// lockFinancialTransactions excludes the importer's stronger table lock before
// the caller holds user/session/original/account locks. Every financial
// orchestration takes this first; PostWithin repeats it defensively for callers
// without prelocks. Acquiring it only after application row locks is too late.
func lockFinancialTransactions(tx *gorm.DB) error {
	return tx.Exec("LOCK TABLE transactions IN ROW EXCLUSIVE MODE").Error
}

// lockAccounts takes row locks on every account a transaction touches, in a
// deterministic order.
func lockAccounts(tx *gorm.DB, movements []Movement) error {
	seen := map[uuid.UUID]bool{}
	ids := make([]uuid.UUID, 0, len(movements))
	for _, m := range movements {
		if !seen[m.AccountID] {
			seen[m.AccountID] = true
			ids = append(ids, m.AccountID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })

	var locked []models.Account
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id IN ?", ids).
		Order("id").
		Find(&locked).Error; err != nil {
		return err
	}
	if len(locked) != len(ids) {
		return fmt.Errorf("ledger: %d of %d accounts in this transaction do not exist", len(ids)-len(locked), len(ids))
	}
	return nil
}

// clubPositionResidual evaluates the identity from Principle VII:
//
//	(bank + court credit + shuttle stock) − Σ player balances − surplus = 0
//
// Assets count positively and everything the club owes counts negatively, which
// is what lets balances be stored with the sign a human would expect while still
// giving a single number that must come to zero.
func clubPositionResidual(tx *gorm.DB) (int64, error) {
	var residual int64
	err := tx.Raw(`
		SELECT COALESCE(SUM(
			CASE WHEN a.kind IN ('bank','court_credit','shuttle_stock')
			     THEN e.amount_cents
			     ELSE -e.amount_cents
			END), 0)
		FROM ledger_entries e
		JOIN accounts a ON a.id = e.account_id
	`).Scan(&residual).Error
	return residual, err
}

// --- account lookup -------------------------------------------------------

// ClubAccountID returns the singleton account of a given kind.
func (s *LedgerService) ClubAccountID(tx *gorm.DB, kind models.AccountKind) (uuid.UUID, error) {
	db := tx
	if db == nil {
		db = database.DB
	}
	var account models.Account
	if err := db.Where("kind = ?", kind).First(&account).Error; err != nil {
		return uuid.Nil, fmt.Errorf("ledger: club account %q missing — has the migration run? %w", kind, err)
	}
	return account.ID, nil
}

// EnsurePlayerAccount creates a member's account if they do not have one yet.
// Idempotent, so it is safe to call on every approval path.
func (s *LedgerService) EnsurePlayerAccount(userID uuid.UUID, name string) (uuid.UUID, error) {
	return ensurePlayerAccount(database.DB, userID, name)
}

func ensurePlayerAccount(db *gorm.DB, userID uuid.UUID, name string) (uuid.UUID, error) {
	var account models.Account
	err := db.Where("user_id = ?", userID).First(&account).Error
	if err == nil {
		return account.ID, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, err
	}

	account = models.Account{
		Kind:   models.AccountKindPlayer,
		UserID: &userID,
		Name:   name,
	}
	result := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoNothing: true}).Create(&account)
	if result.Error != nil {
		return uuid.Nil, result.Error
	}
	if result.RowsAffected == 0 {
		account = models.Account{}
		if err := db.Where("user_id = ?", userID).First(&account).Error; err != nil {
			return uuid.Nil, err
		}
	}
	return account.ID, nil
}

// PlayerAccountID looks up a member's account, creating it if approval predated
// this feature.
func (s *LedgerService) PlayerAccountID(userID uuid.UUID) (uuid.UUID, error) {
	return playerAccountID(database.DB, userID)
}

func playerAccountID(db *gorm.DB, userID uuid.UUID) (uuid.UUID, error) {
	var account models.Account
	err := db.Where("user_id = ?", userID).First(&account).Error
	if err == nil {
		return account.ID, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, err
	}

	var user models.User
	if err := db.First(&user, "id = ?", userID).Error; err != nil {
		return uuid.Nil, err
	}
	return ensurePlayerAccount(db, userID, user.DisplayName())
}

// --- balances -------------------------------------------------------------

// BalanceOf sums an account's entries. There is no cached balance to drift.
func (s *LedgerService) BalanceOf(accountID uuid.UUID) (int64, error) {
	var balance int64
	err := database.DB.Raw(
		`SELECT COALESCE(SUM(amount_cents), 0) FROM ledger_entries WHERE account_id = ?`,
		accountID,
	).Scan(&balance).Error
	return balance, err
}

// BalanceOfUser reports what a member holds. A member with no entries has a
// balance of zero, which is true whether or not their account row exists yet.
func (s *LedgerService) BalanceOfUser(userID uuid.UUID) (int64, error) {
	var balance int64
	err := database.DB.Raw(`
		SELECT COALESCE(SUM(e.amount_cents), 0)
		FROM accounts a
		LEFT JOIN ledger_entries e ON e.account_id = a.id
		WHERE a.user_id = ?
	`, userID).Scan(&balance).Error
	return balance, err
}

// displayNameSQL is models.User.DisplayName in SQL, for a users row under the
// given alias: the nickname, else the first word of the name, each with any
// email address cut at "@" first (models.WithoutAddress). It yields NULL when
// the join found no user, so it can sit inside a COALESCE.
func displayNameSQL(alias string) string {
	return fmt.Sprintf(
		`COALESCE(NULLIF(btrim(split_part(%[1]s.nickname, '@', 1)), ''), split_part(btrim(split_part(%[1]s.name, '@', 1)), ' ', 1))`,
		alias)
}

// AllPlayerBalances lists every approved member with their balance, including
// members who have never transacted — an empty row is information too.
func (s *LedgerService) AllPlayerBalances() ([]PlayerBalance, error) {
	var balances []PlayerBalance
	err := database.DB.Raw(`
		SELECT u.id AS user_id,
		       `+displayNameSQL("u")+` AS name,
		       u.profile_picture,
		       COALESCE(SUM(e.amount_cents), 0) AS balance_cents
		FROM users u
		LEFT JOIN accounts a ON a.user_id = u.id
		LEFT JOIN ledger_entries e ON e.account_id = a.id
		WHERE u.membership_status = ?
		GROUP BY u.id, u.nickname, u.name, u.profile_picture
		ORDER BY `+displayNameSQL("u")+`
	`, models.MembershipApproved).Scan(&balances).Error
	return balances, err
}

// StockPosition reports the shuttle bag: what it is worth and how many are in
// it. Both halves come from the same entries, so they cannot disagree.
func (s *LedgerService) StockPosition(tx *gorm.DB) (money.Stock, error) {
	db := tx
	if db == nil {
		db = database.DB
	}

	var row struct {
		ValueCents int64
		Units      int
	}
	err := db.Raw(`
		SELECT COALESCE(SUM(e.amount_cents), 0) AS value_cents,
		       COALESCE(SUM(e.units), 0)        AS units
		FROM ledger_entries e
		JOIN accounts a ON a.id = e.account_id
		WHERE a.kind = ?
	`, models.AccountKindShuttleStock).Scan(&row).Error
	if err != nil {
		return money.Stock{}, err
	}
	return money.Stock{ValueCents: row.ValueCents, Units: row.Units}, nil
}

// BalanceOfKind sums a club account by kind.
func (s *LedgerService) BalanceOfKind(tx *gorm.DB, kind models.AccountKind) (int64, error) {
	db := tx
	if db == nil {
		db = database.DB
	}

	var balance int64
	err := db.Raw(`
		SELECT COALESCE(SUM(e.amount_cents), 0)
		FROM ledger_entries e
		JOIN accounts a ON a.id = e.account_id
		WHERE a.kind = ?
	`, kind).Scan(&balance).Error
	return balance, err
}

// --- recording money ------------------------------------------------------

// CashInput describes money moving between the club's bank and a member.
//
// RequestID is the submission key (see postCreate). Every HTTP create supplies
// one; only in-process callers that cannot be retried by a client leave it nil.
type CashInput struct {
	RequestID   uuid.UUID
	UserID      uuid.UUID
	AmountCents int64
	OccurredAt  time.Time
	Description string
	CreatedBy   uuid.UUID
}

// RecordTopup records a member paying money into the club.
//
// The cash arrives in the bank and the member gains credit of the same amount:
// the club now holds their money and owes them the value of it.
func (s *LedgerService) RecordTopup(in CashInput) (*models.Transaction, error) {
	return s.recordCash(in, models.TxnPlayerTopup, models.MoneyOperationRecordTopup, 1)
}

// RecordWithdrawal records the club paying a member back — settling up with
// someone who is leaving, or refunding an overpayment.
func (s *LedgerService) RecordWithdrawal(in CashInput) (*models.Transaction, error) {
	return s.recordCash(in, models.TxnWithdrawal, models.MoneyOperationRecordWithdrawal, -1)
}

func (s *LedgerService) recordCash(in CashInput, kind models.TransactionKind, action models.MoneyOperationAction, sign int64) (*models.Transaction, error) {
	if in.AmountCents <= 0 {
		return nil, errors.New("ledger: amount must be greater than zero")
	}

	playerAccount, err := s.PlayerAccountID(in.UserID)
	if err != nil {
		return nil, err
	}
	bank, err := s.ClubAccountID(nil, models.AccountKindBank)
	if err != nil {
		return nil, err
	}

	amount := sign * in.AmountCents
	return s.postCreate(keyedCreate{
		RequestID: in.RequestID,
		Action:    action,
		Contents: map[string]any{
			"user_id":      in.UserID,
			"amount_cents": in.AmountCents,
			"occurred_at":  submittedInstant(in.OccurredAt),
			"description":  in.Description,
		},
		MemberIDs: []uuid.UUID{in.UserID},
	}, PostInput{
		Kind:        kind,
		Description: in.Description,
		OccurredAt:  in.OccurredAt,
		CreatedBy:   in.CreatedBy,
		Movements: []Movement{
			{AccountID: bank, AmountCents: amount},
			{AccountID: playerAccount, AmountCents: amount},
		},
	})
}

// AssetPurchaseInput describes the club converting cash into something it will
// consume later — credit at the venue, or shuttles. RequestID is the submission
// key, as on CashInput.
type AssetPurchaseInput struct {
	RequestID   uuid.UUID
	AmountCents int64
	Units       int // shuttles only
	OccurredAt  time.Time
	Description string
	CreatedBy   uuid.UUID
}

// RecordCourtCreditPurchase records topping up the venue account.
//
// No player balance moves: this is the club swapping one asset for another. It
// is exactly why a single "club balance" cannot answer whether the club is
// square — the money has not gone anywhere, it has only changed form.
func (s *LedgerService) RecordCourtCreditPurchase(in AssetPurchaseInput) (*models.Transaction, error) {
	if in.AmountCents <= 0 {
		return nil, errors.New("ledger: amount must be greater than zero")
	}

	bank, err := s.ClubAccountID(nil, models.AccountKindBank)
	if err != nil {
		return nil, err
	}
	courtCredit, err := s.ClubAccountID(nil, models.AccountKindCourtCredit)
	if err != nil {
		return nil, err
	}

	return s.postCreate(keyedCreate{
		RequestID: in.RequestID,
		Action:    models.MoneyOperationRecordCourtCreditPurchase,
		// Units are ignored for court credit, so they are not part of what the key
		// is bound to either.
		Contents: map[string]any{
			"amount_cents": in.AmountCents,
			"occurred_at":  submittedInstant(in.OccurredAt),
			"description":  in.Description,
		},
	}, PostInput{
		Kind:        models.TxnCourtCreditPurchase,
		Description: in.Description,
		OccurredAt:  in.OccurredAt,
		CreatedBy:   in.CreatedBy,
		Movements: []Movement{
			{AccountID: bank, AmountCents: -in.AmountCents},
			{AccountID: courtCredit, AmountCents: in.AmountCents},
		},
	})
}

// RecordShuttlePurchase records buying shuttles.
//
// Both the value and the count go into stock. Buying at a new price blends
// automatically and never revalues what is already in the bag.
func (s *LedgerService) RecordShuttlePurchase(in AssetPurchaseInput) (*models.Transaction, error) {
	if in.AmountCents <= 0 {
		return nil, errors.New("ledger: amount must be greater than zero")
	}
	if in.Units <= 0 {
		return nil, errors.New("ledger: shuttle count must be greater than zero")
	}

	bank, err := s.ClubAccountID(nil, models.AccountKindBank)
	if err != nil {
		return nil, err
	}
	stock, err := s.ClubAccountID(nil, models.AccountKindShuttleStock)
	if err != nil {
		return nil, err
	}

	units := in.Units
	return s.postCreate(keyedCreate{
		RequestID: in.RequestID,
		Action:    models.MoneyOperationRecordShuttlePurchase,
		Contents: map[string]any{
			"amount_cents": in.AmountCents,
			"units":        in.Units,
			"occurred_at":  submittedInstant(in.OccurredAt),
			"description":  in.Description,
		},
	}, PostInput{
		Kind:        models.TxnShuttlePurchase,
		Description: in.Description,
		OccurredAt:  in.OccurredAt,
		CreatedBy:   in.CreatedBy,
		Movements: []Movement{
			{AccountID: bank, AmountCents: -in.AmountCents},
			{AccountID: stock, AmountCents: in.AmountCents, Units: &units},
		},
	})
}

// --- opening balances -----------------------------------------------------

// OpeningPlayerBalance is one member's carried-over balance at go-live.
type OpeningPlayerBalance struct {
	UserID       uuid.UUID `json:"user_id"`
	BalanceCents int64     `json:"balance_cents"`
}

// OpeningBalancesInput seeds the ledger from whatever the club was using before.
type OpeningBalancesInput struct {
	Players          []OpeningPlayerBalance
	BankCents        int64
	CourtCreditCents int64
	ShuttleUnits     int
	ShuttleCents     int64
	OccurredAt       time.Time
	CreatedBy        uuid.UUID
}

// RecordOpeningBalances writes the club's starting position in one transaction.
//
// Surplus is not supplied by the caller: it is whatever makes the books balance.
// If the club's assets exceed what members have prepaid, that difference is real
// and belongs somewhere, and pretending it is zero would only push the error
// into the first transaction after go-live.
//
// Accepted once. A second call is refused rather than merged, because "seed the
// ledger" twice almost always means someone ran the import script again.
func (s *LedgerService) RecordOpeningBalances(in OpeningBalancesInput) (*models.Transaction, error) {
	var existing int64
	if err := database.DB.Model(&models.Transaction{}).
		Where("kind = ?", models.TxnOpeningBalance).Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, ErrOpeningBalancesAlreadyRecorded()
	}
	if in.ShuttleUnits < 0 || in.ShuttleCents < 0 {
		return nil, errors.New("ledger: opening shuttle stock cannot be negative")
	}

	movements := make([]Movement, 0, len(in.Players)+4)

	var playerTotal int64
	for _, p := range in.Players {
		if p.BalanceCents == 0 {
			continue
		}
		accountID, err := s.PlayerAccountID(p.UserID)
		if err != nil {
			return nil, err
		}
		movements = append(movements, Movement{AccountID: accountID, AmountCents: p.BalanceCents})
		playerTotal += p.BalanceCents
	}

	assets := map[models.AccountKind]int64{
		models.AccountKindBank:         in.BankCents,
		models.AccountKindCourtCredit:  in.CourtCreditCents,
		models.AccountKindShuttleStock: in.ShuttleCents,
	}
	var assetTotal int64
	for _, kind := range []models.AccountKind{
		models.AccountKindBank, models.AccountKindCourtCredit, models.AccountKindShuttleStock,
	} {
		amount := assets[kind]
		assetTotal += amount
		if amount == 0 && !(kind == models.AccountKindShuttleStock && in.ShuttleUnits > 0) {
			continue
		}
		accountID, err := s.ClubAccountID(nil, kind)
		if err != nil {
			return nil, err
		}
		movement := Movement{AccountID: accountID, AmountCents: amount}
		if kind == models.AccountKindShuttleStock {
			units := in.ShuttleUnits
			movement.Units = &units
		}
		movements = append(movements, movement)
	}

	// The balancing figure.
	if surplus := assetTotal - playerTotal; surplus != 0 {
		accountID, err := s.ClubAccountID(nil, models.AccountKindSurplus)
		if err != nil {
			return nil, err
		}
		movements = append(movements, Movement{AccountID: accountID, AmountCents: surplus})
	}

	if len(movements) == 0 {
		return nil, errors.New("ledger: opening balances would move nothing")
	}

	return s.Post(PostInput{
		Kind:        models.TxnOpeningBalance,
		Description: "Opening balances at go-live",
		OccurredAt:  in.OccurredAt,
		CreatedBy:   in.CreatedBy,
		Movements:   movements,
	})
}

// --- reversal -------------------------------------------------------------

// ReverseTransaction undoes a transaction by posting its exact negation.
//
// Negation is correct by construction: if the original balanced, so does its
// mirror image, which means a reversal can never fail the invariant check. It
// also means the inverse needs only the original movements. Session reversals
// additionally coordinate settlement state through SettlementService. Balances
// unwind correctly even if the members involved have transacted since, because
// entries accumulate rather than snapshot.
func (s *LedgerService) ReverseTransaction(transactionID uuid.UUID, description string, createdBy uuid.UUID) (*models.Transaction, error) {
	// Transaction identity/kind is immutable. Discover session transactions before
	// locking anything: settlement and reversal must both lock the session first.
	var original models.Transaction
	if err := database.DB.Select("id", "kind").First(&original, "id = ?", transactionID).Error; err != nil {
		return nil, err
	}
	if original.Kind == models.TxnSessionSettlement {
		var settlement models.Settlement
		if err := database.DB.Where("transaction_id = ?", transactionID).First(&settlement).Error; err != nil {
			return nil, err
		}
		return NewSettlementService(s).ReverseSettlement(settlement.ID, description, createdBy)
	}

	var result *models.Transaction
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockFinancialTransactions(tx); err != nil {
			return err
		}
		var err error
		result, err = s.reverseTransactionWithin(tx, transactionID, createdBy, reversalOptions{Description: description})
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// reversalOptions carries what a reversal records beyond the exact inverse.
type reversalOptions struct {
	// Description is the reversal's own ledger text. Empty uses a default.
	Description string
	// Reason is stored as the reversal's correction_reason and, for a plain
	// shared-expense reversal, appended to the members' notice.
	Reason string
	// MoneyOperationID and OperationStep link the reversal to the reviewed
	// submission that posted it, when there is one.
	MoneyOperationID *uuid.UUID
	OperationStep    *int16
	// Amend marks the reversal half of an amend: the replacement follows in the
	// same transaction and members get one amended notice instead of a reversal.
	Amend bool
}

// reverseTransactionWithin appends an exact inverse in the caller's transaction.
// For a session transaction, only settlement orchestration may call this, with
// the session and settlement already locked. Lock order is session -> settlement
// -> original transaction -> affected accounts in ID order. Settle shares the
// session-first order; asset purchase correction also locks its original before accounts.
//
// The inverse is dated at the original's occurred_at, so running balances read
// as if the original had never been there (spec 018). Reversals posted before
// that rule keep the date they were recorded with.
func (s *LedgerService) reverseTransactionWithin(tx *gorm.DB, transactionID uuid.UUID, createdBy uuid.UUID, opts reversalOptions) (*models.Transaction, error) {
	// The row lock is what makes the already-reversed check below sound. Two
	// concurrent reversals of one transaction queue here; the second resumes only
	// after the first commits, so its count sees that reversal and it is refused
	// the same way a sequential retry is. Without the lock both would pass the
	// count and the loser would fail on the unique index instead, as a raw
	// database error. TestConcurrentTransactionReversalsPostExactlyOne holds this.
	var original models.Transaction
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Entries").First(&original, "id = ?", transactionID).Error; err != nil {
		return nil, err
	}
	if original.Kind == models.TxnReversal {
		return nil, newLedgerError(CodeReversalNotAllowed, 422, "A reversal cannot be reversed. Record a new transaction instead.")
	}
	if original.Kind == models.TxnSplitwiseImport || original.Kind == models.TxnImportAssets {
		return nil, errors.New("imported history requires a reviewed correction, not an individual reversal")
	}
	if original.Kind == models.TxnBalanceCorrection {
		return nil, errors.New("correct the current asset balance with a new audited correction instead of reversing this snapshot")
	}

	var alreadyReversed int64
	if err := tx.Model(&models.Transaction{}).
		Where("reverses_transaction_id = ?", transactionID).Count(&alreadyReversed).Error; err != nil {
		return nil, err
	}
	if alreadyReversed > 0 {
		return nil, ErrTransactionAlreadyReversed()
	}

	movements := make([]Movement, 0, len(original.Entries))
	for _, entry := range original.Entries {
		movement := Movement{AccountID: entry.AccountID, AmountCents: -entry.AmountCents}
		if entry.Units != nil {
			negated := -*entry.Units
			movement.Units = &negated
		}
		movements = append(movements, movement)
	}
	if len(movements) == 0 {
		return nil, errors.New("ledger: nothing to reverse")
	}
	description := opts.Description
	if description == "" {
		description = "Reversal of " + string(original.Kind)
	}
	// Stop the original notices that have not gone out yet. Whatever has already
	// been sent cannot be recalled, so a reversal notice is queued after posting.
	if original.Kind == models.TxnSharedExpense {
		if err := suppressReceiptsWithin(tx, sharedExpenseReceiptKey(original.ID)); err != nil {
			return nil, err
		}
	}

	reversal, err := s.PostWithin(tx, PostInput{
		Kind:                  models.TxnReversal,
		SessionID:             original.SessionID,
		ReversesTransactionID: &original.ID,
		CorrectionReason:      opts.Reason,
		MoneyOperationID:      opts.MoneyOperationID,
		OperationStep:         opts.OperationStep,
		Description:           description,
		OccurredAt:            original.OccurredAt,
		CreatedBy:             createdBy,
		Movements:             movements,
	})
	if err != nil {
		return nil, err
	}
	if original.Kind == models.TxnSharedExpense && !opts.Amend {
		if err := s.queueSharedExpenseReversalWithin(tx, &original, reversal, opts.Reason); err != nil {
			return nil, err
		}
	}
	return reversal, nil
}

// --- club position --------------------------------------------------------

// ClubAssets is where the club's money actually is.
//
// Only one of the three is cash. The other two are money already spent on things
// the club will consume: credit sitting at the venue, and shuttles sitting in a
// bag. Looking at any one of them in isolation answers nothing.
type ClubAssets struct {
	BankCents         int64   `json:"bank_cents"`
	CourtCreditCents  int64   `json:"court_credit_cents"`
	ShuttleStockCents int64   `json:"shuttle_stock_cents"`
	ShuttleStockUnits int     `json:"shuttle_stock_units"`
	TotalCents        int64   `json:"total_cents"`
	BankAsOf          *string `json:"bank_as_of"`
	CourtCreditAsOf   *string `json:"court_credit_as_of"`
	ShuttleStockAsOf  *string `json:"shuttle_stock_as_of"`
	ShuttleAuditedOn  *string `json:"shuttle_audited_on"`
}

type ClubLiabilities struct {
	PlayerBalancesCents int64 `json:"player_balances_cents"`
}

// PositionWarning is something the admin should act on before the next session.
type PositionWarning struct {
	Code          string     `json:"code"`
	Message       string     `json:"message"`
	NextSessionID *uuid.UUID `json:"next_session_id,omitempty"`
}

// ClubPosition answers the question the club actually cares about: is what we
// hold equal to what members have prepaid?
type ClubPosition struct {
	AssetsPending bool              `json:"assets_pending"`
	Assets        ClubAssets        `json:"assets"`
	Liabilities   ClubLiabilities   `json:"liabilities"`
	SurplusCents  int64             `json:"surplus_cents"`
	Balanced      bool              `json:"balanced"`
	Warnings      []PositionWarning `json:"warnings"`
}

// Position assembles the club's standing.
//
// Balanced restates the invariant for the reader. It is always true in normal
// operation, because a posting that would falsify it is rolled back — so a false
// here means something wrote entries without going through LedgerService.
func (s *LedgerService) Position() (*ClubPosition, error) {
	var pending int64
	if err := database.DB.Model(&models.SplitwiseImport{}).Where("assets_confirmed = false").Count(&pending).Error; err != nil {
		return nil, err
	}
	bank, err := s.BalanceOfKind(nil, models.AccountKindBank)
	if err != nil {
		return nil, err
	}
	courtCredit, err := s.BalanceOfKind(nil, models.AccountKindCourtCredit)
	if err != nil {
		return nil, err
	}
	stock, err := s.StockPosition(nil)
	if err != nil {
		return nil, err
	}
	surplus, err := s.BalanceOfKind(nil, models.AccountKindSurplus)
	if err != nil {
		return nil, err
	}

	var playerTotal int64
	if err := database.DB.Raw(`
		SELECT COALESCE(SUM(e.amount_cents), 0)
		FROM ledger_entries e
		JOIN accounts a ON a.id = e.account_id
		WHERE a.kind = ?
	`, models.AccountKindPlayer).Scan(&playerTotal).Error; err != nil {
		return nil, err
	}

	assets := ClubAssets{
		BankCents:         bank,
		CourtCreditCents:  courtCredit,
		ShuttleStockCents: stock.ValueCents,
		ShuttleStockUnits: stock.Units,
		TotalCents:        bank + courtCredit + stock.ValueCents,
	}
	if err := s.assetDates(&assets); err != nil {
		return nil, err
	}

	warnings, err := s.positionWarnings(courtCredit, stock)
	if err != nil {
		return nil, err
	}

	return &ClubPosition{
		AssetsPending: pending > 0,
		Assets:        assets,
		Liabilities:   ClubLiabilities{PlayerBalancesCents: playerTotal},
		SurplusCents:  surplus,
		Balanced:      assets.TotalCents-playerTotal-surplus == 0,
		Warnings:      warnings,
	}, nil
}

// assetDates reports recorded movements, not today's date. The import uses
// synthetic timestamps for ordering, so its verified snapshot uses its cutoff.
// Buying or consuming shuttles must never claim a new physical stock audit.
func (s *LedgerService) assetDates(assets *ClubAssets) error {
	var dates ClubAssets
	err := database.DB.Raw(`
		WITH movements AS (
			SELECT a.kind, t.kind AS transaction_kind,
			       COALESCE(i.cutoff, (t.occurred_at AT TIME ZONE 'Australia/Sydney')::date) AS on_date,
			       NOT EXISTS (SELECT 1 FROM transactions r WHERE r.reverses_transaction_id = t.id) AS unreversed
			FROM ledger_entries e
			JOIN accounts a ON a.id = e.account_id
			JOIN transactions t ON t.id = e.transaction_id
			LEFT JOIN splitwise_imports i ON i.asset_transaction_id = t.id AND i.assets_confirmed
			WHERE a.kind IN ('bank', 'court_credit', 'shuttle_stock')
		)
		SELECT to_char(MAX(on_date) FILTER (WHERE kind = 'bank'), 'YYYY-MM-DD') AS bank_as_of,
		       to_char(MAX(on_date) FILTER (WHERE kind = 'court_credit'), 'YYYY-MM-DD') AS court_credit_as_of,
		       to_char(MAX(on_date) FILTER (WHERE kind = 'shuttle_stock'), 'YYYY-MM-DD') AS shuttle_stock_as_of,
		       to_char(MAX(on_date) FILTER (WHERE kind = 'shuttle_stock' AND unreversed
		         AND transaction_kind IN ('opening_balance', 'import_assets')), 'YYYY-MM-DD') AS shuttle_audited_on
		FROM movements
	`).Scan(&dates).Error
	assets.BankAsOf = dates.BankAsOf
	assets.CourtCreditAsOf = dates.CourtCreditAsOf
	assets.ShuttleStockAsOf = dates.ShuttleStockAsOf
	assets.ShuttleAuditedOn = dates.ShuttleAuditedOn
	return err
}

// positionWarnings looks ahead to the next session and says whether the club can
// actually pay for it.
//
// The venue only sells credit in fixed blocks, so running out is not a smooth
// slide into overdraft — it is a session that cannot be paid for until someone
// remembers to top up.
func (s *LedgerService) positionWarnings(courtCredit int64, stock money.Stock) ([]PositionWarning, error) {
	warnings := []PositionWarning{}

	var club models.Club
	if err := database.DB.First(&club).Error; err != nil {
		return warnings, nil
	}

	var next models.Session
	err := database.DB.
		Where("ends_at IS NOT NULL AND ends_at >= ? AND status = ?", utils.NowInSydney(), models.SessionStatusOpen).
		Order("ends_at ASC").
		First(&next).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return warnings, nil
	}
	if err != nil {
		return warnings, err
	}

	nextCourtCost := int64(club.BaseHours * float64(club.BaseRateCents))
	if courtCredit < nextCourtCost {
		warnings = append(warnings, PositionWarning{
			Code: "court_credit_short",
			Message: fmt.Sprintf(
				"Court credit covers %s; the next session needs %s. Top up the venue account.",
				formatCents(courtCredit), formatCents(nextCourtCost)),
			NextSessionID: &next.ID,
		})
	}

	nextShuttles := int(club.BaseHours * club.ShuttlesPerHour)
	if stock.Units < nextShuttles {
		warnings = append(warnings, PositionWarning{
			Code: "shuttle_stock_short",
			Message: fmt.Sprintf(
				"The bag holds %d shuttles; the next session uses %d. Buy another tube.",
				stock.Units, nextShuttles),
			NextSessionID: &next.ID,
		})
	}

	return warnings, nil
}

// IntegrityReport recomputes everything from the entries themselves.
type IntegrityReport struct {
	Balanced      bool  `json:"balanced"`
	ResidualCents int64 `json:"residual_cents"`
	EntriesCheck  int64 `json:"entries_checked"`
	Accounts      int64 `json:"accounts"`
}

// Integrity checks the invariant independently of the code that maintains it.
//
// LedgerService asserts the identity on every write, so this should never
// disagree. That is exactly why it is worth having: a check that can only ever
// confirm what another part of the system already believes is worth running when
// you want to know whether to trust the system at all.
func (s *LedgerService) Integrity() (*IntegrityReport, error) {
	residual, err := clubPositionResidual(database.DB)
	if err != nil {
		return nil, err
	}

	var entries, accounts int64
	if err := database.DB.Model(&models.LedgerEntry{}).Count(&entries).Error; err != nil {
		return nil, err
	}
	if err := database.DB.Model(&models.Account{}).Count(&accounts).Error; err != nil {
		return nil, err
	}

	return &IntegrityReport{
		Balanced:      residual == 0,
		ResidualCents: residual,
		EntriesCheck:  entries,
		Accounts:      accounts,
	}, nil
}

// formatCents renders cents as dollars for warning copy. Display only — never
// feed the result back into a calculation.
func formatCents(cents int64) string {
	negative := cents < 0
	if negative {
		cents = -cents
	}
	text := fmt.Sprintf("$%d.%02d", cents/100, cents%100)
	if negative {
		return "-" + text
	}
	return text
}
