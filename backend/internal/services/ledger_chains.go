package services

import (
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/models"
	"gorm.io/gorm"
)

// LedgerHistoryItem is one amend or reversal in a chain, as the ledger row and
// the settlement page show it. Changes lists only members whose amount moved.
type LedgerHistoryItem struct {
	Action          string               `json:"action"` // "amended" or "reversed"
	RecordedAt      time.Time            `json:"recorded_at"`
	ActorName       string               `json:"actor_name"`
	Reason          string               `json:"reason"`
	OldTotalCents   int64                `json:"old_total_cents"`
	NewTotalCents   *int64               `json:"new_total_cents,omitempty"`
	Changes         []AmendChange        `json:"changes"`
	TopupBefore     *TopupHistoryVersion `json:"topup_before,omitempty"`
	TopupAfter      *TopupHistoryVersion `json:"topup_after,omitempty"`
	TopupReversalID *uuid.UUID           `json:"topup_reversal_id,omitempty"`
}

type TopupHistoryVersion struct {
	TransactionID uuid.UUID `json:"transaction_id"`
	OccurredAt    time.Time `json:"occurred_at"`
	Description   string    `json:"description"`
}

func topupHistoryVersion(txn *models.Transaction) *TopupHistoryVersion {
	return &TopupHistoryVersion{txn.ID, txn.OccurredAt, txn.Description}
}

// transactionChain is an original transaction, each replacement that amended
// it, and the reversal of every version that no longer stands.
type transactionChain struct {
	versions  []*models.Transaction
	reversals map[uuid.UUID]*models.Transaction // keyed by the version reversed
}

func (c *transactionChain) root() *models.Transaction { return c.versions[0] }
func (c *transactionChain) last() *models.Transaction { return c.versions[len(c.versions)-1] }

// live reports whether the chain's last version still stands.
func (c *transactionChain) live() bool { return c.reversals[c.last().ID] == nil }

func (c *transactionChain) amended() bool { return len(c.versions) > 1 }

// all is every transaction in the chain: versions and their reversals.
func (c *transactionChain) all() []*models.Transaction {
	out := append([]*models.Transaction(nil), c.versions...)
	for _, v := range c.versions {
		if r := c.reversals[v.ID]; r != nil {
			out = append(out, r)
		}
	}
	return out
}

// separateReversal reports whether a version's reversal keeps its own ledger
// row. Since spec 018 a reversal is dated at the version it reverses, so it
// folds into the chain's row. A reversal recorded before then is dated when it
// was recorded; folding it in would move the chain to that date, so it stays a
// row of its own and running balances stay correct on both dates.
func (c *transactionChain) separateReversal(v *models.Transaction) bool {
	r := c.reversals[v.ID]
	return r != nil && !r.OccurredAt.Equal(v.OccurredAt)
}

// grouped is every transaction the chain's single row stands for: all of it,
// less any reversal that keeps its own row.
func (c *transactionChain) grouped() []*models.Transaction {
	out := append([]*models.Transaction(nil), c.versions...)
	for _, v := range c.versions {
		if r := c.reversals[v.ID]; r != nil && !c.separateReversal(v) {
			out = append(out, r)
		}
	}
	return out
}

// boundary is the transaction whose position places the chain's single ledger
// row: the final reversal when nothing stands and that reversal is dated at the
// version, otherwise the current version. Every earlier version and its
// reversal share a date and sort before it, so running balances at the
// boundary already include everything the row stands for.
func (c *transactionChain) boundary() *models.Transaction {
	if r := c.reversals[c.last().ID]; r != nil && !c.separateReversal(c.last()) {
		return r
	}
	return c.last()
}

// latestReason is the reason of the most recent amend or reversal.
func (c *transactionChain) latestReason() string {
	for k := len(c.versions) - 1; k >= 0; k-- {
		if r := c.reversals[c.versions[k].ID]; r != nil {
			return chainReason(c, k)
		}
	}
	return ""
}

func chainReason(c *transactionChain, k int) string {
	r := c.reversals[c.versions[k].ID]
	if r.CorrectionReason != "" {
		return r.CorrectionReason
	}
	if k+1 < len(c.versions) && c.versions[k+1].CorrectionReason != "" {
		return c.versions[k+1].CorrectionReason
	}
	return r.Description
}

// buildTransactionChains links versions through corrects_transaction_id and
// attaches reversals, in chain order.
func buildTransactionChains(versions, reversals []models.Transaction) []*transactionChain {
	byID := map[uuid.UUID]*models.Transaction{}
	for i := range versions {
		byID[versions[i].ID] = &versions[i]
	}
	correctedBy := map[uuid.UUID]*models.Transaction{}
	for i := range versions {
		if id := versions[i].CorrectsTransactionID; id != nil && byID[*id] != nil {
			correctedBy[*id] = &versions[i]
		}
	}
	reversalOf := map[uuid.UUID]*models.Transaction{}
	for i := range reversals {
		if id := reversals[i].ReversesTransactionID; id != nil {
			reversalOf[*id] = &reversals[i]
		}
	}
	var chains []*transactionChain
	for i := range versions {
		v := &versions[i]
		if v.CorrectsTransactionID != nil && byID[*v.CorrectsTransactionID] != nil {
			continue // not a root
		}
		chain := &transactionChain{reversals: map[uuid.UUID]*models.Transaction{}}
		for cur, seen := v, map[uuid.UUID]bool{}; cur != nil && !seen[cur.ID]; cur = correctedBy[cur.ID] {
			seen[cur.ID] = true
			chain.versions = append(chain.versions, cur)
			if r := reversalOf[cur.ID]; r != nil {
				chain.reversals[cur.ID] = r
			}
		}
		chains = append(chains, chain)
	}
	sort.Slice(chains, func(i, j int) bool { return chains[i].root().ID.String() < chains[j].root().ID.String() })
	return chains
}

var chainKinds = []models.TransactionKind{models.TxnSessionSettlement, models.TxnSharedExpense, models.TxnPlayerTopup}

// loadTransactionChains reads every settlement and shared expense chain.
func loadTransactionChains(tx *gorm.DB) ([]*transactionChain, error) {
	var versions, reversals []models.Transaction
	if err := tx.Where("kind IN ?", chainKinds).Order("occurred_at, created_at, id").Find(&versions).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("kind = ? AND reverses_transaction_id IN (SELECT id FROM transactions WHERE kind IN ?)", models.TxnReversal, chainKinds).Find(&reversals).Error; err != nil {
		return nil, err
	}
	return buildTransactionChains(versions, reversals), nil
}

// loadChainFor reads the one chain a version belongs to.
func loadChainFor(db *gorm.DB, transactionID uuid.UUID) (*transactionChain, error) {
	var cur models.Transaction
	if err := db.First(&cur, "id = ?", transactionID).Error; err != nil {
		return nil, err
	}
	for steps := 0; cur.CorrectsTransactionID != nil && steps < 1000; steps++ {
		var prev models.Transaction
		if err := db.First(&prev, "id = ?", *cur.CorrectsTransactionID).Error; err != nil {
			return nil, err
		}
		cur = prev
	}
	versions := []models.Transaction{cur}
	for steps := 0; steps < 1000; steps++ {
		var next models.Transaction
		err := db.Where("corrects_transaction_id = ?", versions[len(versions)-1].ID).First(&next).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			break
		}
		if err != nil {
			return nil, err
		}
		versions = append(versions, next)
	}
	ids := make([]uuid.UUID, len(versions))
	for i := range versions {
		ids[i] = versions[i].ID
	}
	var reversals []models.Transaction
	if err := db.Where("reverses_transaction_id IN ?", ids).Find(&reversals).Error; err != nil {
		return nil, err
	}
	chains := buildTransactionChains(versions, reversals)
	if len(chains) != 1 {
		return nil, errors.New("ledger: transaction chain is not linear")
	}
	return chains[0], nil
}

// versionAmounts is one version's total and per-member amounts.
type versionAmounts struct {
	total   int64
	amounts map[uuid.UUID]int64
	paid    map[uuid.UUID]int64
}

// chainHistory lists a chain's amends and reversals, newest first.
func chainHistory(c *transactionChain, amountsOf func(uuid.UUID) versionAmounts, users map[uuid.UUID]models.User) []LedgerHistoryItem {
	items := []LedgerHistoryItem{}
	for k := len(c.versions) - 1; k >= 0; k-- {
		r := c.reversals[c.versions[k].ID]
		if r == nil {
			continue
		}
		old := amountsOf(c.versions[k].ID)
		item := LedgerHistoryItem{Action: "reversed", RecordedAt: r.CreatedAt, Reason: chainReason(c, k), OldTotalCents: old.total}
		if actor, ok := users[r.CreatedBy]; ok {
			item.ActorName = actor.DisplayName()
		}
		next := versionAmounts{}
		if k+1 < len(c.versions) {
			next = amountsOf(c.versions[k+1].ID)
			total := next.total
			item.Action, item.NewTotalCents = "amended", &total
		}
		if c.root().Kind == models.TxnPlayerTopup {
			item.TopupBefore = topupHistoryVersion(c.versions[k])
			item.TopupReversalID = &r.ID
			if k+1 < len(c.versions) {
				item.TopupAfter = topupHistoryVersion(c.versions[k+1])
			}
		}
		item.Changes = historyChanges(old, next, users)
		items = append(items, item)
	}
	return items
}

func historyChanges(old, next versionAmounts, users map[uuid.UUID]models.User) []AmendChange {
	ids := map[uuid.UUID]bool{}
	for _, m := range []map[uuid.UUID]int64{old.amounts, old.paid, next.amounts, next.paid} {
		for id := range m {
			ids[id] = true
		}
	}
	changes := []AmendChange{}
	for id := range ids {
		change := AmendChange{UserID: id, MemberName: userDisplayName(users, id), OldCents: old.amounts[id], NewCents: next.amounts[id], OldPaidCents: old.paid[id], NewPaidCents: next.paid[id]}
		if change.changed() {
			changes = append(changes, change)
		}
	}
	sortChanges(changes)
	return changes
}

func settlementAmounts(record *models.Settlement) versionAmounts {
	out := versionAmounts{amounts: map[uuid.UUID]int64{}}
	if record == nil {
		return out
	}
	for _, line := range record.Lines {
		out.amounts[line.UserID] += line.AmountCents
		out.total += line.AmountCents
	}
	return out
}

func expenseAmounts(v *expenseVersion) versionAmounts {
	if v == nil {
		return versionAmounts{}
	}
	return versionAmounts{total: v.total, amounts: v.shares, paid: v.paid}
}

func usersByID(db *gorm.DB, ids []uuid.UUID) (map[uuid.UUID]models.User, error) {
	out := map[uuid.UUID]models.User{}
	if len(ids) == 0 {
		return out, nil
	}
	var users []models.User
	if err := db.Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, u := range users {
		out[u.ID] = u
	}
	return out, nil
}

// settlementChainDetails adds the chain's amend state and history to a
// settlement view.
func settlementChainDetails(db *gorm.DB, view *SettlementView, transactionID uuid.UUID) error {
	chain, err := loadChainFor(db, transactionID)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(chain.versions))
	for _, v := range chain.versions {
		ids = append(ids, v.ID)
	}
	var records []models.Settlement
	if err := db.Preload("Lines").Where("transaction_id IN ?", ids).Find(&records).Error; err != nil {
		return err
	}
	byTxn := map[uuid.UUID]*models.Settlement{}
	userIDs := []uuid.UUID{}
	for i := range records {
		byTxn[records[i].TransactionID] = &records[i]
		for _, line := range records[i].Lines {
			userIDs = append(userIDs, line.UserID)
		}
	}
	for _, t := range chain.all() {
		userIDs = append(userIDs, t.CreatedBy)
	}
	users, err := usersByID(db, userIDs)
	if err != nil {
		return err
	}
	view.Amended = chain.amended()
	view.Reason = chain.latestReason()
	view.History = chainHistory(chain, func(id uuid.UUID) versionAmounts { return settlementAmounts(byTxn[id]) }, users)
	return nil
}

func userDisplayName(users map[uuid.UUID]models.User, id uuid.UUID) string {
	u, ok := users[id]
	if !ok {
		return ""
	}
	return u.DisplayName()
}
