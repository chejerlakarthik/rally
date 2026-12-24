package services

import (
	"bytes"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm"
)

// An activity is either one account movement or one complete game. A game has
// no single member balance: its balances belong to the shares inside it.
//
// A settlement or shared expense chain (spec 018) is one activity: the original,
// each replacement and their reversals, shown at the current version with the
// history inside.
type LedgerActivityView struct {
	ID           uuid.UUID           `json:"id"`
	OccurredAt   time.Time           `json:"occurred_at"`
	Entry        *LedgerEntryView    `json:"entry,omitempty"`
	Game         *LedgerGameView     `json:"game,omitempty"`
	Expense      *LedgerExpenseView  `json:"expense,omitempty"`
	TopupHistory []LedgerHistoryItem `json:"topup_history,omitempty"`
	formerTopups map[uuid.UUID]LedgerEntryView
	order        ledgerOrder
}

type LedgerGameView struct {
	SessionID         uuid.UUID         `json:"session_id"`
	Title             string            `json:"title"`
	PlayedDate        string            `json:"played_date"`
	DateBasis         string            `json:"date_basis"`
	Source            string            `json:"source,omitempty"`
	TotalChargedCents int64             `json:"total_charged_cents"`
	Reversed          bool              `json:"reversed"`
	SourceCount       int               `json:"source_count"`
	Shares            []LedgerGameShare `json:"shares"`
	// Native settlements only. TransactionID and SettlementID are the current
	// version's, which the amend and reverse routes take.
	TransactionID *uuid.UUID          `json:"transaction_id,omitempty"`
	SettlementID  *uuid.UUID          `json:"settlement_id,omitempty"`
	Amended       bool                `json:"amended"`
	Reason        string              `json:"reason"`
	History       []LedgerHistoryItem `json:"history"`
}

// LedgerExpenseView is one shared expense chain. Shares are rebuilt from the
// stored inputs and checked against the ledger; when that is not possible,
// SharesAvailable is false and each share carries only its net amount.
type LedgerExpenseView struct {
	TransactionID   uuid.UUID            `json:"transaction_id"`
	Description     string               `json:"description"`
	Category        string               `json:"category"`
	OccurredOn      string               `json:"occurred_on"`
	TotalCents      int64                `json:"total_cents"`
	Payer           LedgerExpensePayer   `json:"payer"`
	SplitMethod     string               `json:"split_method"`
	Reversed        bool                 `json:"reversed"`
	Amended         bool                 `json:"amended"`
	Reason          string               `json:"reason"`
	SharesAvailable bool                 `json:"shares_available"`
	Shares          []LedgerExpenseShare `json:"shares"`
	History         []LedgerHistoryItem  `json:"history"`
}

type LedgerExpensePayer struct {
	UserID *uuid.UUID `json:"user_id,omitempty"`
	Name   string     `json:"name"`
	Bank   bool       `json:"bank"`
}

// LedgerExpenseShare is one member's part. AmountCents is their balance change,
// PaidCents less ShareCents. A paying member who is not splitting has a zero
// share; a member only on an earlier version has zeros throughout.
type LedgerExpenseShare struct {
	ID                uuid.UUID  `json:"id"`
	UserID            *uuid.UUID `json:"user_id"`
	MemberName        string     `json:"member_name"`
	Inactive          bool       `json:"inactive"`
	ShareCents        int64      `json:"share_cents"`
	PaidCents         int64      `json:"paid_cents"`
	AmountCents       int64      `json:"amount_cents"`
	BalanceAfterCents int64      `json:"balance_after_cents"`
	accountID         uuid.UUID
}

type LedgerGameShare struct {
	ID                uuid.UUID  `json:"id"`
	UserID            *uuid.UUID `json:"user_id,omitempty"`
	MemberName        string     `json:"member_name"`
	Inactive          bool       `json:"inactive"`
	ChargeCents       int64      `json:"charge_cents"`
	PaidCents         int64      `json:"paid_cents"`
	AmountCents       int64      `json:"amount_cents"`
	BalanceAfterCents int64      `json:"balance_after_cents"`
	// Former marks a member who was only on an earlier version of the chain:
	// an amend removed them, so they are listed with $0 but did not play.
	Former     bool     `json:"former,omitempty"`
	GuestNames []string `json:"guest_names,omitempty"`
	accountID  uuid.UUID
}

type ledgerOrder struct {
	occurredAt time.Time
	createdAt  time.Time
	id         uuid.UUID
}

func (a ledgerOrder) before(b ledgerOrder) bool {
	if !a.occurredAt.Equal(b.occurredAt) {
		return a.occurredAt.Before(b.occurredAt)
	}
	if !a.createdAt.Equal(b.createdAt) {
		return a.createdAt.Before(b.createdAt)
	}
	return bytes.Compare(a.id[:], b.id[:]) < 0
}

func entryOrder(e LedgerEntryView) ledgerOrder { return ledgerOrder{e.OccurredAt, e.CreatedAt, e.ID} }

type gameActivityBuilder struct {
	activity LedgerActivityView
	shares   map[uuid.UUID]*LedgerGameShare
}

// Activity groups before filtering and paging. Reading a consistent snapshot
// keeps source shares, account balances and page totals in step during writes.
func (s *LedgerService) Activity(filter LedgerHistoryFilter) ([]LedgerActivityView, int64, error) {
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	views := []LedgerActivityView{}
	var total int64
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		all, err := readLedgerActivities(tx)
		if err != nil {
			return err
		}
		category, kind := filter.classification()
		for _, item := range all {
			if category != "" &&
				!(item.Entry != nil && (item.Entry.Category == category || item.Entry.OriginalKind == kind)) &&
				!(category == "session" && item.Game != nil) &&
				!(category == "shared_expense" && item.Expense != nil) {
				continue
			}
			if filter.UserID != nil {
				mine := item.Entry != nil && item.Entry.UserID != nil && *item.Entry.UserID == *filter.UserID
				if item.Game != nil {
					for _, share := range item.Game.Shares {
						if share.UserID != nil && *share.UserID == *filter.UserID {
							mine = true
							break
						}
					}
				}
				if item.Expense != nil {
					for _, share := range item.Expense.Shares {
						if share.UserID != nil && *share.UserID == *filter.UserID {
							mine = true
							break
						}
					}
				}
				if former, ok := item.formerTopups[*filter.UserID]; ok {
					item.Entry = &former
					mine = true
				}
				if !mine {
					continue
				}
			}
			if total >= int64(filter.Offset) && len(views) < filter.Limit {
				views = append(views, item)
			}
			total++
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return views, total, err
}

func readLedgerActivities(tx *gorm.DB) ([]LedgerActivityView, error) {
	var history []LedgerEntryView
	if err := tx.Raw(ledgerHistorySQL + "SELECT * FROM history ORDER BY occurred_at, created_at, id").Scan(&history).Error; err != nil {
		return nil, err
	}
	byAccount := map[uuid.UUID][]LedgerEntryView{}
	transactionEnd := map[uuid.UUID]ledgerOrder{}
	category := map[uuid.UUID]string{}
	topupEntries := map[uuid.UUID]LedgerEntryView{}
	for _, e := range history {
		byAccount[e.AccountID] = append(byAccount[e.AccountID], e)
		if e.Kind == models.TxnPlayerTopup && e.UserID != nil {
			topupEntries[e.TransactionID] = e
		}
		transactionEnd[e.TransactionID] = entryOrder(e)
		if _, ok := category[e.TransactionID]; !ok {
			category[e.TransactionID] = e.Category
		}
	}
	// balanceAt is an account's running balance at a group's accounting boundary.
	balanceAt := func(accountID uuid.UUID, boundary ledgerOrder) int64 {
		entries := byAccount[accountID]
		i := sort.Search(len(entries), func(i int) bool { return boundary.before(entryOrder(entries[i])) })
		if i > 0 {
			return entries[i-1].BalanceAfterCents
		}
		return 0
	}
	orderOf := func(t *models.Transaction) ledgerOrder {
		if end, ok := transactionEnd[t.ID]; ok {
			return end
		}
		return ledgerOrder{t.OccurredAt, t.CreatedAt, t.ID}
	}
	represented := map[uuid.UUID]bool{}
	games := map[string]*gameActivityBuilder{}
	attach := func(g *gameActivityBuilder, t *models.Transaction) {
		represented[t.ID] = true
		end, ok := transactionEnd[t.ID]
		if !ok {
			end = ledgerOrder{t.OccurredAt, t.CreatedAt, t.ID}
		}
		if g.activity.order.before(end) {
			g.activity.order = end
			g.activity.OccurredAt = t.OccurredAt
		}
	}

	// Imports retain actual gross charges and paid-on-behalf amounts. Net ledger
	// credits alone cannot tell us a payer's own share of the expense.
	var records []models.SplitwiseRecord
	if err := tx.Preload("Transaction").Preload("Changes.Participant.User").Where("is_session = true").Order("row_number, id").Find(&records).Error; err != nil {
		return nil, err
	}
	for _, r := range records {
		if r.Transaction == nil {
			return nil, errors.New("imported game transaction missing")
		}
		key := r.ImportID.String() + "/" + r.PlayedDate.Format("2006-01-02")
		g := games[key]
		if g == nil {
			g = &gameActivityBuilder{activity: LedgerActivityView{ID: r.ID, Game: &LedgerGameView{SessionID: r.ID, Title: r.Description, PlayedDate: r.PlayedDate.Format("2006-01-02"), DateBasis: r.DateBasis, Source: "splitwise"}}, shares: map[uuid.UUID]*LedgerGameShare{}}
			games[key] = g
		}
		attach(g, r.Transaction)
		g.activity.Game.SourceCount++
		for _, c := range r.Changes {
			if c.ChargeCents == nil || (*c.ChargeCents == 0 && c.PaidCents == 0) {
				continue
			}
			p := c.Participant
			if p == nil {
				return nil, errors.New("imported game participant missing")
			}
			share := g.shares[p.AccountID]
			if share == nil {
				share = &LedgerGameShare{ID: p.AccountID, accountID: p.AccountID, UserID: p.UserID, MemberName: strings.TrimSuffix(p.SourceName, " (removed)"), Inactive: p.User == nil}
				if p.User != nil {
					share.MemberName = p.User.DisplayName()
					share.Inactive = p.User.MembershipStatus == models.MembershipRemoved
				}
				g.shares[p.AccountID] = share
			}
			share.ChargeCents += *c.ChargeCents
			share.PaidCents += c.PaidCents
			share.AmountCents += c.NetCents
		}
	}

	// Native charge lines include comped members and guests even when no ledger
	// entry was needed. Combine guest charges into their host's account share.
	chains, err := loadTransactionChains(tx)
	if err != nil {
		return nil, err
	}
	var allUsers []models.User
	if err := tx.Find(&allUsers).Error; err != nil {
		return nil, err
	}
	users := map[uuid.UUID]models.User{}
	for _, u := range allUsers {
		users[u.ID] = u
	}
	var accounts []models.Account
	if err := tx.Where("kind = ?", models.AccountKindPlayer).Find(&accounts).Error; err != nil {
		return nil, err
	}
	accountByUser := map[uuid.UUID]uuid.UUID{}
	for _, a := range accounts {
		if a.UserID != nil {
			accountByUser[*a.UserID] = a.ID
		}
	}
	var settlements []models.Settlement
	if err := tx.Preload("Session").Preload("Lines", orderChargeLines).Find(&settlements).Error; err != nil {
		return nil, err
	}
	settlementByTxn := map[uuid.UUID]*models.Settlement{}
	for i := range settlements {
		settlementByTxn[settlements[i].TransactionID] = &settlements[i]
	}
	expenseVersions, err := readExpenseVersions(tx, chains)
	if err != nil {
		return nil, err
	}
	var otherActivities []LedgerActivityView
	for _, chain := range chains {
		boundaryTxn := chain.boundary()
		boundary := orderOf(boundaryTxn)
		display := chain.last()
		switch chain.root().Kind {
		case models.TxnPlayerTopup:
			entry, exists := topupEntries[display.ID]
			if !exists {
				continue
			}
			entry.BalanceAfterCents = balanceAt(entry.AccountID, boundary)
			entry.Reversed = !chain.live()
			activity := LedgerActivityView{ID: chain.root().ID, OccurredAt: boundaryTxn.OccurredAt, Entry: &entry, order: boundary}
			activity.TopupHistory = chainHistory(chain, func(id uuid.UUID) versionAmounts {
				version, ok := topupEntries[id]
				if !ok {
					return versionAmounts{}
				}
				return versionAmounts{total: version.AmountCents, amounts: map[uuid.UUID]int64{*version.UserID: version.AmountCents}}
			}, users)
			activity.formerTopups = map[uuid.UUID]LedgerEntryView{}
			for _, version := range chain.versions {
				prior, ok := topupEntries[version.ID]
				if ok && *prior.UserID != *entry.UserID {
					former := entry
					former.UserID = prior.UserID
					former.MemberName = prior.MemberName
					former.Inactive = prior.Inactive
					former.AmountCents = 0
					former.BalanceAfterCents = balanceAt(prior.AccountID, boundary)
					activity.formerTopups[*prior.UserID] = former
				}
			}
			for _, txn := range chain.grouped() {
				represented[txn.ID] = true
			}
			otherActivities = append(otherActivities, activity)
		case models.TxnSessionSettlement:
			record := settlementByTxn[display.ID]
			if record == nil || record.Session == nil {
				continue // left as plain entries rather than hiding money
			}
			settlementID, transactionID := record.ID, display.ID
			game := &LedgerGameView{SessionID: record.SessionID, Title: record.Session.Title, PlayedDate: record.Session.SessionDate.Format("2006-01-02"), DateBasis: "title",
				Reversed: !chain.live(), SourceCount: 1, TransactionID: &transactionID, SettlementID: &settlementID,
				Amended: chain.amended(), Reason: chain.latestReason(),
				History: chainHistory(chain, func(id uuid.UUID) versionAmounts { return settlementAmounts(settlementByTxn[id]) }, users)}
			g := &gameActivityBuilder{activity: LedgerActivityView{ID: chain.root().ID, OccurredAt: boundaryTxn.OccurredAt, Game: game, order: boundary}, shares: map[uuid.UUID]*LedgerGameShare{}}
			games[chain.root().ID.String()] = g
			for _, t := range chain.grouped() {
				represented[t.ID] = true
			}
			addShare := func(userID uuid.UUID) (*LedgerGameShare, error) {
				share := g.shares[userID]
				if share == nil {
					u, ok := users[userID]
					if !ok {
						return nil, errors.New("settled game member missing")
					}
					id := userID
					share = &LedgerGameShare{ID: userID, UserID: &id, accountID: accountByUser[userID], MemberName: u.DisplayName(), Inactive: u.MembershipStatus == models.MembershipRemoved}
					g.shares[userID] = share
				}
				return share, nil
			}
			for _, line := range record.Lines {
				share, err := addShare(line.UserID)
				if err != nil {
					return nil, err
				}
				share.ChargeCents += line.AmountCents
				share.AmountCents -= line.AmountCents
				if line.GuestName != "" {
					share.GuestNames = append(share.GuestNames, line.GuestName)
				}
			}
			// A member an amend removed still finds the chain, with a $0 share.
			for _, v := range chain.versions {
				if other := settlementByTxn[v.ID]; other != nil && v.ID != display.ID {
					for _, line := range other.Lines {
						_, present := g.shares[line.UserID]
						share, err := addShare(line.UserID)
						if err != nil {
							return nil, err
						}
						if !present {
							share.Former = true
						}
					}
				}
			}
		case models.TxnSharedExpense:
			version := expenseVersions[display.ID]
			if version == nil {
				continue
			}
			view := &LedgerExpenseView{
				TransactionID: display.ID, Description: display.Description, Category: category[display.ID],
				OccurredOn: display.OccurredAt.In(utils.SydneyLocation).Format("2006-01-02"), TotalCents: version.total,
				Reversed: !chain.live(), Amended: chain.amended(), Reason: chain.latestReason(), SharesAvailable: !version.fromLedger,
				History: chainHistory(chain, func(id uuid.UUID) versionAmounts { return expenseAmounts(expenseVersions[id]) }, users),
			}
			if !version.fromLedger {
				view.SplitMethod = version.input.SplitMethod
			}
			switch {
			case version.input.PayerUserID != nil:
				id := *version.input.PayerUserID
				view.Payer = LedgerExpensePayer{UserID: &id, Name: userDisplayName(users, id)}
			case version.bankPaid:
				view.Payer = LedgerExpensePayer{Name: clubBankPayerName, Bank: true}
			}
			members := version.members()
			for _, v := range chain.versions {
				if other := expenseVersions[v.ID]; other != nil {
					for id := range other.members() {
						if !members[id] {
							members[id] = false
						}
					}
				}
			}
			for id, current := range members {
				userID := id
				u := users[id]
				share := LedgerExpenseShare{ID: id, UserID: &userID, MemberName: u.DisplayName(), Inactive: u.MembershipStatus == models.MembershipRemoved, accountID: accountByUser[id]}
				if current {
					share.AmountCents = version.net[id]
					if !version.fromLedger {
						share.ShareCents, share.PaidCents = version.shares[id], version.paid[id]
					}
				}
				share.BalanceAfterCents = balanceAt(share.accountID, boundary)
				view.Shares = append(view.Shares, share)
			}
			sort.Slice(view.Shares, func(i, j int) bool {
				a, b := view.Shares[i], view.Shares[j]
				if a.MemberName != b.MemberName {
					return a.MemberName < b.MemberName
				}
				return bytes.Compare(a.ID[:], b.ID[:]) < 0
			})
			if view.Shares == nil {
				view.Shares = []LedgerExpenseShare{}
			}
			for _, t := range chain.grouped() {
				represented[t.ID] = true
			}
			otherActivities = append(otherActivities, LedgerActivityView{ID: chain.root().ID, OccurredAt: boundaryTxn.OccurredAt, Expense: view, order: boundary})
		}
	}

	activities := make([]LedgerActivityView, 0, len(games)+len(otherActivities)+len(history))
	activities = append(activities, otherActivities...)
	for _, g := range games {
		game := g.activity.Game
		game.Shares = make([]LedgerGameShare, 0, len(g.shares))
		if game.Source == "splitwise" {
			game.History = []LedgerHistoryItem{}
		}
		for _, share := range g.shares {
			// A group's last posting is its accounting boundary. This also includes
			// unrelated intervening top-ups between regular and extra-hour imports.
			share.BalanceAfterCents = balanceAt(share.accountID, g.activity.order)
			game.TotalChargedCents += share.ChargeCents
			sort.Strings(share.GuestNames)
			game.Shares = append(game.Shares, *share)
		}
		sort.Slice(game.Shares, func(i, j int) bool {
			a, b := game.Shares[i], game.Shares[j]
			if a.MemberName != b.MemberName {
				return a.MemberName < b.MemberName
			}
			return bytes.Compare(a.ID[:], b.ID[:]) < 0
		})
		activities = append(activities, g.activity)
	}
	for i := range history {
		e := &history[i]
		if represented[e.TransactionID] {
			continue
		}
		activities = append(activities, LedgerActivityView{ID: e.ID, OccurredAt: e.OccurredAt, Entry: e, order: entryOrder(*e)})
	}
	sort.Slice(activities, func(i, j int) bool { return activities[j].order.before(activities[i].order) })
	return activities, nil
}

// readExpenseVersions reads every shared expense version in the chains as
// shares, with one query for the entries and one for the stored inputs.
func readExpenseVersions(tx *gorm.DB, chains []*transactionChain) (map[uuid.UUID]*expenseVersion, error) {
	var txns []models.Transaction
	for _, chain := range chains {
		if chain.root().Kind != models.TxnSharedExpense {
			continue
		}
		for _, v := range chain.versions {
			txns = append(txns, *v)
		}
	}
	ids := make([]uuid.UUID, len(txns))
	for i := range txns {
		ids[i] = txns[i].ID
	}
	entries, err := loadExpenseEntries(tx, ids)
	if err != nil {
		return nil, err
	}
	ops, err := loadMoneyOperations(tx, txns)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]*expenseVersion{}
	for i := range txns {
		var op *models.MoneyOperation
		if txns[i].MoneyOperationID != nil {
			op = ops[*txns[i].MoneyOperationID]
		}
		out[txns[i].ID] = buildExpenseVersion(&txns[i], entries[txns[i].ID], op)
	}
	return out, nil
}
