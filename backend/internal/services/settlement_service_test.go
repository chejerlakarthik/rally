package services

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm/clause"
)

// settlementFixture sets the club up the way it actually plays: one court, a
// standing two-hour Tuesday booking, and a bag holding two $50 tubes.
type settlementFixture struct {
	ledger     *LedgerService
	settlement *SettlementService
	sessions   *SessionService
	admin      models.User
	session    *models.Session
}

func newSettlementFixture(t *testing.T, stockUnits int, stockCents int64) *settlementFixture {
	t.Helper()
	requireDB(t)

	_, sessionService, _ := newTestServices(t)
	ledger := NewLedgerService()
	admin := newUser(t, "admin")
	promoteAdmin(t, &admin)

	session, err := sessionService.CreateSession(CreateSessionInput{
		Title:       "Tuesday Social",
		SessionDate: utils.NowInSydney().AddDate(0, 0, -1),
		StartTime:   "20:00",
		EndTime:     "22:00",
		Courts:      1,
		CreatedBy:   admin.ID,
	})
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	if stockUnits > 0 {
		if _, err := ledger.RecordShuttlePurchase(AssetPurchaseInput{
			AmountCents: stockCents, Units: stockUnits, Description: "tubes", CreatedBy: admin.ID,
		}); err != nil {
			t.Fatalf("failed to stock shuttles: %v", err)
		}
	}

	// Enough court credit that settlement is never the thing that runs it dry.
	if _, err := ledger.RecordCourtCreditPurchase(AssetPurchaseInput{
		AmountCents: 50000, Description: "venue top-up", CreatedBy: admin.ID,
	}); err != nil {
		t.Fatalf("failed to buy court credit: %v", err)
	}

	return &settlementFixture{
		ledger:     ledger,
		settlement: NewSettlementService(ledger),
		sessions:   sessionService,
		admin:      admin,
		session:    session,
	}
}

func (f *settlementFixture) member(t *testing.T, label string) models.User {
	t.Helper()
	user := newUser(t, label)
	if _, err := f.ledger.EnsurePlayerAccount(user.ID, user.Name); err != nil {
		t.Fatalf("failed to create account for %s: %v", label, err)
	}
	return user
}

func ptrFloat(v float64) *float64 { return &v }

// The worked example from data-model.md, end to end.
//
// Six heads on the base band — five members plus a guest hosted by the admin —
// and four staying for the extra hour. Stock holds 24 shuttles bought for $100.
func TestSettleWorkedExample(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)

	members := make([]models.User, 5)
	for i := range members {
		members[i] = f.member(t, "player")
	}

	// members[0..2] plus the admin's guest stay for the extra hour.
	lines := []LineInput{
		{UserID: members[0].ID, InBase: true, InExtra: true},
		{UserID: members[1].ID, InBase: true, InExtra: true},
		{UserID: members[2].ID, InBase: true, InExtra: true},
		{UserID: members[3].ID, InBase: true, InExtra: false},
		{UserID: members[4].ID, InBase: true, InExtra: false},
		{UserID: f.admin.ID, GuestName: "Sanjay", InBase: true, InExtra: true},
	}

	_, preview, err := f.settlement.Settle(SettleInput{
		SessionID:  f.session.ID,
		ExtraHours: ptrFloat(1),
		Lines:      lines,
		SettledBy:  f.admin.ID,
	})
	if err != nil {
		t.Fatalf("settle failed: %v", err)
	}

	base := preview.Bands["base"]
	if base.CourtCents != 6000 {
		t.Errorf("base court = %d, want 6000 (2h at $30)", base.CourtCents)
	}
	if base.ShuttleUnits != 10 || base.ShuttleCents != 4167 {
		t.Errorf("base shuttles = %d units / %d cents, want 10 / 4167", base.ShuttleUnits, base.ShuttleCents)
	}
	if base.TotalCents != 10167 {
		t.Errorf("base band total = %d, want 10167", base.TotalCents)
	}
	if base.Heads != 6 {
		t.Errorf("base heads = %d, want 6 — the guest counts", base.Heads)
	}

	extra := preview.Bands["extra"]
	if extra.CourtCents != 2300 {
		t.Errorf("extra court = %d, want 2300 (1h at $23)", extra.CourtCents)
	}
	if extra.ShuttleUnits != 5 || extra.ShuttleCents != 2083 {
		t.Errorf("extra shuttles = %d units / %d cents, want 5 / 2083", extra.ShuttleUnits, extra.ShuttleCents)
	}
	if extra.TotalCents != 4383 {
		t.Errorf("extra band total = %d, want 4383", extra.TotalCents)
	}
	if extra.Heads != 4 {
		t.Errorf("extra heads = %d, want 4", extra.Heads)
	}

	if preview.Totals.ChargedCents != 14550 {
		t.Errorf("charged = %d, want 14550", preview.Totals.ChargedCents)
	}
	if got := preview.Totals.CourtCents + preview.Totals.ShuttleCents; got != preview.Totals.ChargedCents {
		t.Errorf("charged %d but consumed %d — the split must be exact",
			preview.Totals.ChargedCents, got)
	}
	if preview.StockAfter.Units != 9 || preview.StockAfter.AmountCents != 3750 {
		t.Errorf("stock after = %+v, want {9 3750}", preview.StockAfter)
	}

	assertBalanced(t)
}

// The band split is the point of the whole design: someone who went home after
// the standard hours pays nothing toward the extension, and the people who
// stayed cover it between them.
func TestSettleEarlyLeaverDoesNotSubsidiseTheExtraHour(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)

	stayed := f.member(t, "stayed")
	wentHome := f.member(t, "wenthome")

	_, preview, err := f.settlement.Settle(SettleInput{
		SessionID:  f.session.ID,
		ExtraHours: ptrFloat(1),
		Lines: []LineInput{
			{UserID: stayed.ID, InBase: true, InExtra: true},
			{UserID: wentHome.ID, InBase: true, InExtra: false},
		},
		SettledBy: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	byUser := map[uuid.UUID]int64{}
	for _, line := range preview.Lines {
		byUser[line.UserID] = line.AmountCents
	}

	// The base band is an odd number of cents, so one of the two carries the
	// extra cent — what matters is that the early leaver pays a base share and
	// nothing more.
	baseTotal := preview.Bands["base"].TotalCents
	extraTotal := preview.Bands["extra"].TotalCents

	leaver := byUser[wentHome.ID]
	if leaver != baseTotal/2 && leaver != baseTotal/2+1 {
		t.Errorf("early leaver charged %d, want half the base band (%d or %d) and no more",
			leaver, baseTotal/2, baseTotal/2+1)
	}
	if got := byUser[stayed.ID]; got != baseTotal-leaver+extraTotal {
		t.Errorf("the player who stayed was charged %d, want their base share plus the whole extra hour (%d)",
			got, baseTotal-leaver+extraTotal)
	}
	if leaver+byUser[stayed.ID] != baseTotal+extraTotal {
		t.Errorf("charges sum to %d, want %d", leaver+byUser[stayed.ID], baseTotal+extraTotal)
	}

	assertBalanced(t)
}

// Comping is the club's decision, so the club bears it: the comped player still
// counts as a head, nobody else's charge moves, and the waived share lands on
// surplus.
func TestSettleCompedPlayerIsAbsorbedByTheClub(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)

	a := f.member(t, "alpha")
	b := f.member(t, "bravo")
	guest := f.member(t, "charlie")

	uncomped, err := f.settlement.Preview(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: a.ID, InBase: true},
			{UserID: b.ID, InBase: true},
			{UserID: guest.ID, InBase: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, preview, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: a.ID, InBase: true},
			{UserID: b.ID, InBase: true},
			{UserID: guest.ID, InBase: true, Comped: true},
		},
		SettledBy: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	charged := map[uuid.UUID]int64{}
	before := map[uuid.UUID]int64{}
	for _, line := range preview.Lines {
		charged[line.UserID] = line.AmountCents
	}
	for _, line := range uncomped.Lines {
		before[line.UserID] = line.AmountCents
	}

	if charged[a.ID] != before[a.ID] || charged[b.ID] != before[b.ID] {
		t.Errorf("comping changed someone else's charge: %d→%d and %d→%d",
			before[a.ID], charged[a.ID], before[b.ID], charged[b.ID])
	}
	if charged[guest.ID] != 0 {
		t.Errorf("comped player charged %d, want 0", charged[guest.ID])
	}

	surplus, _ := f.ledger.BalanceOfKind(nil, models.AccountKindSurplus)
	if surplus != -before[guest.ID] {
		t.Errorf("surplus = %d, want %d — the club absorbs the waived share",
			surplus, -before[guest.ID])
	}

	assertBalanced(t)
}

// A guest is a head in the split, and the charge lands on their host.
func TestSettleGuestChargesTheHost(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)

	host := f.member(t, "host")
	other := f.member(t, "other")

	_, preview, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: host.ID, InBase: true},
			{UserID: host.ID, GuestName: "Sanjay", InBase: true},
			{UserID: other.ID, InBase: true},
		},
		SettledBy: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if preview.Bands["base"].Heads != 3 {
		t.Errorf("heads = %d, want 3 — a guest dilutes the cost like anyone else", preview.Bands["base"].Heads)
	}

	hostAccount, _ := f.ledger.PlayerAccountID(host.ID)
	otherAccount, _ := f.ledger.PlayerAccountID(other.ID)
	hostBalance, _ := f.ledger.BalanceOf(hostAccount)
	otherBalance, _ := f.ledger.BalanceOf(otherAccount)

	// The host pays roughly twice what a single player pays: their own share and
	// their guest's.
	if hostBalance >= otherBalance {
		t.Errorf("host balance %d should be further down than a single player's %d", hostBalance, otherBalance)
	}
	if hostBalance > otherBalance*2+1 || hostBalance < otherBalance*2-1 {
		t.Errorf("host charged %d, want about twice a single share (%d)", -hostBalance, -otherBalance*2)
	}

	// The guest is named in history without having an account.
	var lines []models.ChargeLine
	database.DB.Where("guest_name <> ''").Find(&lines)
	if len(lines) != 1 || lines[0].GuestName != "Sanjay" {
		t.Errorf("expected one guest line named Sanjay, got %+v", lines)
	}

	assertBalanced(t)
}

// Short stock is a domain condition with a fix attached, not a failure. Nothing
// may be written, or the admin would have to unpick a half-settled session.
func TestSettleRefusesWhenStockIsShort(t *testing.T) {
	f := newSettlementFixture(t, 3, 1250)
	player := f.member(t, "player")

	_, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	})

	var ledgerErr *LedgerError
	if !errors.As(err, &ledgerErr) || ledgerErr.Code != CodeShuttleStockShort {
		t.Fatalf("got %v, want %s", err, CodeShuttleStockShort)
	}
	if ledgerErr.Details["required_units"] != 10 || ledgerErr.Details["available_units"] != 3 {
		t.Errorf("details = %v, want required 10 and available 3", ledgerErr.Details)
	}

	var settlements int64
	database.DB.Model(&models.Settlement{}).Count(&settlements)
	if settlements != 0 {
		t.Errorf("%d settlements written despite the shortfall", settlements)
	}

	// Recording the missing purchase and retrying must then work.
	if _, err := f.ledger.RecordShuttlePurchase(AssetPurchaseInput{
		AmountCents: 5000, Units: 12, Description: "1 tube", CreatedBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatalf("settle after restocking failed: %v", err)
	}

	assertBalanced(t)
}

// Settlement is a one-way door, with a way back through reversal.
func TestSettleRefusesASecondSettlement(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	in := SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	}
	settlement, _, err := f.settlement.Settle(in)
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = f.settlement.Settle(in)
	var ledgerErr *LedgerError
	if !errors.As(err, &ledgerErr) || ledgerErr.Code != CodeSessionAlreadySettled {
		t.Fatalf("got %v, want %s", err, CodeSessionAlreadySettled)
	}

	// Reversing frees the session, and re-settling with a different list works.
	if _, err := f.settlement.ReverseSettlement(settlement.ID, "wrong player list", f.admin.ID); err != nil {
		t.Fatalf("reversal failed: %v", err)
	}

	account, _ := f.ledger.PlayerAccountID(player.ID)
	if balance, _ := f.ledger.BalanceOf(account); balance != 0 {
		t.Errorf("balance after reversal = %d, want 0", balance)
	}

	other := f.member(t, "other")
	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: player.ID, InBase: true},
			{UserID: other.ID, InBase: true},
		},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatalf("re-settling after reversal failed: %v", err)
	}

	assertBalanced(t)
}

// Reversal must put the shuttles back in the bag as well as the money.
func TestReverseSettlementRestoresStock(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	settlement, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.settlement.ReverseSettlement(settlement.ID, "", f.admin.ID); err != nil {
		t.Fatal(err)
	}

	stock, _ := f.ledger.StockPosition(nil)
	if stock.Units != 24 || stock.ValueCents != 10000 {
		t.Errorf("stock after reversal = %+v, want the original {10000 24}", stock)
	}
	assertBalanced(t)
}

// Settled sessions must be immune to later rate changes.
func TestSettlementSnapshotsRates(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	settlement, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	var club models.Club
	if err := database.DB.First(&club).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.DB.Model(&club).
		Updates(map[string]any{"base_rate_cents": 9999, "shuttles_per_hour": 99}).Error; err != nil {
		t.Fatal(err)
	}

	var reloaded models.Settlement
	if err := database.DB.First(&reloaded, "id = ?", settlement.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reloaded.BaseRateCents != 3000 {
		t.Errorf("settled rate reads %d after a club rate change, want the snapshotted 3000", reloaded.BaseRateCents)
	}
	if reloaded.ShuttlesPerHour != 5 {
		t.Errorf("settled shuttle rate reads %g, want the snapshotted 5", reloaded.ShuttlesPerHour)
	}
}

// A session with nobody on it is the admin covering the night, not an error.
func TestSettleWithNobodyChargedFallsToSurplus(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	_, preview, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true, Comped: true}},
		SettledBy: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if preview.Totals.ChargedCents != 0 {
		t.Errorf("charged = %d, want 0", preview.Totals.ChargedCents)
	}

	surplus, _ := f.ledger.BalanceOfKind(nil, models.AccountKindSurplus)
	if surplus != -preview.Bands["base"].TotalCents {
		t.Errorf("surplus = %d, want the whole band absorbed (%d)", surplus, -preview.Bands["base"].TotalCents)
	}
	assertBalanced(t)
}

// Settling must not touch the bank: that cash moved when members topped up and
// when the admin bought credit and shuttles.
func TestSettleDoesNotTouchTheBank(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	if _, err := f.ledger.RecordTopup(CashInput{
		UserID: player.ID, AmountCents: 5000, CreatedBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}
	bankBefore, _ := f.ledger.BalanceOfKind(nil, models.AccountKindBank)

	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}

	bankAfter, _ := f.ledger.BalanceOfKind(nil, models.AccountKindBank)
	if bankAfter != bankBefore {
		t.Errorf("bank moved from %d to %d during settlement", bankBefore, bankAfter)
	}
	assertBalanced(t)
}

// The default participant list is everyone who said they were coming, no-shows
// included: the court was booked for them.
func TestSettleDefaultsToEveryoneWhoSaidTheyWereComing(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	rsvpService := NewRSVPService()

	coming := f.member(t, "coming")
	alsoComing := f.member(t, "alsocoming")
	notComing := f.member(t, "notcoming")

	// The fixture session is in the past, so the RSVP deadline has gone; record
	// these as the admin, which is how a late change gets in.
	for _, entry := range []struct {
		user   models.User
		status models.RSVPStatus
	}{
		{coming, models.RSVPStatusIn},
		{alsoComing, models.RSVPStatusIn},
		{notComing, models.RSVPStatusOut},
	} {
		if _, err := rsvpService.CreateOrUpdateRSVP(RSVPInput{
			SessionID: f.session.ID, UserID: entry.user.ID, Status: entry.status,
		}, true); err != nil {
			t.Fatal(err)
		}
	}

	preview, err := f.settlement.Preview(SettleInput{SessionID: f.session.ID})
	if err != nil {
		t.Fatal(err)
	}

	if preview.Bands["base"].Heads != 2 {
		t.Errorf("heads = %d, want 2 — only those who said they were coming", preview.Bands["base"].Heads)
	}
	for _, line := range preview.Lines {
		if line.UserID == notComing.ID {
			t.Error("a player who said they were not coming is on the settlement")
		}
	}
}

// Two admins pressing settle at the same moment must produce one settlement, not
// two sets of charges. Mirrors the existing RSVP capacity concurrency test.
func TestSettleIsSafeUnderConcurrency(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	const attempts = 8
	var wg sync.WaitGroup
	results := make([]error, attempts)

	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, err := f.settlement.Settle(SettleInput{
				SessionID: f.session.ID,
				Lines:     []LineInput{{UserID: player.ID, InBase: true}},
				SettledBy: f.admin.ID,
			})
			results[idx] = err
		}(i)
	}
	wg.Wait()

	var succeeded int
	for _, err := range results {
		if err == nil {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Errorf("%d of %d concurrent settle attempts succeeded, want exactly 1", succeeded, attempts)
	}

	var settlements int64
	database.DB.Model(&models.Settlement{}).Where("reversed_at IS NULL").Count(&settlements)
	if settlements != 1 {
		t.Errorf("%d live settlements, want 1", settlements)
	}
	var receipts int64
	if err := database.DB.Model(&models.Notification{}).Where("notification_type = ?", models.NotificationSessionCharge).Count(&receipts).Error; err != nil {
		t.Fatal(err)
	}
	if receipts != 1 {
		t.Fatalf("concurrent confirmation created %d receipts, want one for the charged member", receipts)
	}

	assertBalanced(t)
}

// A cancelled session has nothing to settle.
func TestSettleRefusesACancelledSession(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	if err := database.DB.Model(&models.Session{}).
		Where("id = ?", f.session.ID).
		Update("status", models.SessionStatusCancelled).Error; err != nil {
		t.Fatal(err)
	}

	_, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	})

	var ledgerErr *LedgerError
	if !errors.As(err, &ledgerErr) || ledgerErr.Code != CodeNotSettleable {
		t.Fatalf("got %v, want %s", err, CodeNotSettleable)
	}
}

// Charges must sum to the cost exactly, at every awkward headcount.
func TestSettleSplitIsExactAtEveryHeadcount(t *testing.T) {
	for n := 1; n <= 7; n++ {
		f := newSettlementFixture(t, 24, 10000)

		lines := make([]LineInput, 0, n)
		for i := 0; i < n; i++ {
			lines = append(lines, LineInput{UserID: f.member(t, "p").ID, InBase: true, InExtra: true})
		}

		_, preview, err := f.settlement.Settle(SettleInput{
			SessionID:  f.session.ID,
			ExtraHours: ptrFloat(1),
			Lines:      lines,
			SettledBy:  f.admin.ID,
		})
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}

		consumed := preview.Totals.CourtCents + preview.Totals.ShuttleCents
		if preview.Totals.ChargedCents != consumed {
			t.Errorf("n=%d: charged %d but consumed %d", n, preview.Totals.ChargedCents, consumed)
		}

		var lineTotal int64
		for _, line := range preview.Lines {
			lineTotal += line.AmountCents
		}
		if lineTotal != consumed {
			t.Errorf("n=%d: lines sum to %d, want %d", n, lineTotal, consumed)
		}
	}
}

// --- User Story 4: balance reminders --------------------------------------

// notifierFor attaches a recorder to the fixture's settlement service.
func (f *settlementFixture) withNotifier() *recordingNotifier {
	notifier := &recordingNotifier{}
	f.settlement = f.settlement.WithNotifier(notifier)
	return notifier
}

func (n *recordingNotifier) typeFor(userID uuid.UUID) models.NotificationType {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, sent := range n.sent {
		if sent.UserID == userID {
			return sent.Type
		}
	}
	return ""
}

func (n *recordingNotifier) countFor(userID uuid.UUID) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	var count int
	for _, sent := range n.sent {
		if sent.UserID == userID {
			count++
		}
	}
	return count
}

// Two tiers: still positive but low, and actually in debt.
func TestSettleNotifiesPlayersWhoDroppedBelowTheLine(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	notifier := f.withNotifier()

	low := f.member(t, "low")
	negative := f.member(t, "negative")
	comfortable := f.member(t, "comfortable")

	// A base band across three heads is about $33.89 each. Top them up so each
	// lands in a different tier afterwards.
	for user, amount := range map[uuid.UUID]int64{
		low.ID:         3500,  // ends just under the $20 threshold
		negative.ID:    1000,  // ends in debt
		comfortable.ID: 10000, // ends comfortably clear
	} {
		if _, err := f.ledger.RecordTopup(CashInput{UserID: user, AmountCents: amount, CreatedBy: f.admin.ID}); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: low.ID, InBase: true},
			{UserID: negative.ID, InBase: true},
			{UserID: comfortable.ID, InBase: true},
		},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}

	if got := notifier.typeFor(low.ID); got != models.NotificationSessionCharge {
		t.Errorf("low-balance player got %q, want %q", got, models.NotificationSessionCharge)
	}
	if got := notifier.typeFor(negative.ID); got != models.NotificationSessionCharge {
		t.Errorf("player in debt got %q, want %q", got, models.NotificationSessionCharge)
	}
	if got := notifier.countFor(comfortable.ID); got != 1 {
		t.Errorf("comfortable player received %d receipts, want 1", got)
	}
}

// The accepted gap in the design: reminders are settlement-driven, so a member
// who is low but did not play hears nothing. Asserting it means the behaviour is
// a decision rather than an accident.
func TestSettleDoesNotNotifyMembersWhoDidNotPlay(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	notifier := f.withNotifier()

	played := f.member(t, "played")
	absent := f.member(t, "absent")

	// The absent member is already below the threshold.
	if _, err := f.ledger.RecordTopup(CashInput{UserID: absent.ID, AmountCents: 500, CreatedBy: f.admin.ID}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: played.ID, InBase: true}},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}

	if got := notifier.countFor(absent.ID); got != 0 {
		t.Errorf("a member who did not play was notified %d times, want 0", got)
	}
	if got := notifier.countFor(played.ID); got != 1 {
		t.Errorf("the player who played was notified %d times, want 1", got)
	}
}

// A member who hosted a guest paid twice but is still one person.
func TestSettleNotifiesAHostOnlyOnce(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	notifier := f.withNotifier()

	host := f.member(t, "host")

	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: host.ID, InBase: true},
			{UserID: host.ID, GuestName: "Sanjay", InBase: true},
		},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}

	if got := notifier.countFor(host.ID); got != 1 {
		t.Errorf("host notified %d times, want 1", got)
	}
}

// A comped participant still receives a zero-cost receipt.
func TestSettleIncludesAZeroCostReceiptForACompedPlayer(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	notifier := f.withNotifier()

	comped := f.member(t, "comped")
	paying := f.member(t, "paying")

	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines: []LineInput{
			{UserID: comped.ID, InBase: true, Comped: true},
			{UserID: paying.ID, InBase: true},
		},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatal(err)
	}

	if got := notifier.countFor(comped.ID); got != 1 {
		t.Errorf("comped player received %d receipts, want 1", got)
	}
}

// Settling without a notifier configured must not blow up — notifications are
// optional infrastructure, and the club still needs to be able to settle.
func TestSettleWorksWithoutANotifier(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	player := f.member(t, "player")

	if _, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID,
		Lines:     []LineInput{{UserID: player.ID, InBase: true}},
		SettledBy: f.admin.ID,
	}); err != nil {
		t.Fatalf("settling without a notifier failed: %v", err)
	}
	assertBalanced(t)
}

func TestCountedSettlementWithGuestCompAndPartialExtension(t *testing.T) {
	f := newSettlementFixture(t, 10, 1200)
	host := f.member(t, "host")
	comp := f.member(t, "comp")
	count := 5
	input := SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID, ActualShuttles: &count, ExtraHours: ptrFloat(2),
		Lines: []LineInput{
			{UserID: host.ID, InBase: true},
			{UserID: host.ID, GuestName: "Guest", InBase: true, InExtra: true},
			{UserID: comp.ID, InBase: true, InExtra: true, Comped: true},
		}}
	preview, err := f.settlement.Preview(input)
	if err != nil {
		t.Fatal(err)
	}
	input.ExpectedPreview = preview.Fingerprint
	record, posted, err := f.settlement.Settle(input)
	if err != nil {
		t.Fatal(err)
	}
	if record.ActualShuttles == nil || *record.ActualShuttles != count || preview.Fingerprint != posted.Fingerprint {
		t.Fatalf("posted count or preview changed: %+v", record)
	}
	// Base: 6300 / 3. Extension: 4900 / 2. The club covers one full share.
	if posted.Lines[0].AmountCents != 2100 || posted.Lines[1].AmountCents != 4550 || posted.Lines[2].AmountCents != 0 || posted.Totals.SurplusCents != -4550 {
		t.Fatalf("unexpected charges: %+v", posted)
	}
	stock, err := f.ledger.StockPosition(nil)
	if err != nil || stock.Units != 5 || stock.ValueCents != 600 {
		t.Fatalf("stock: %+v, %v", stock, err)
	}
	assertBalanced(t)
}

func TestHourlyLateArrivalWorkedExample(t *testing.T) {
	f := newSettlementFixture(t, 0, 0)
	in := SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID, ExtraHours: ptrFloat(1), ShuttlesPerHour: ptrFloat(0)}
	for i := 0; i < 6; i++ {
		hours := []int{1, 2, 3}
		if i == 5 {
			hours = []int{2, 3}
		}
		in.Lines = append(in.Lines, LineInput{UserID: f.member(t, "player").ID, HoursPlayed: hours})
	}
	preview, err := f.settlement.Preview(in)
	if err != nil {
		t.Fatal(err)
	}
	if late := preview.Lines[5].AmountCents; late != 883 && late != 884 {
		t.Fatalf("late arrival owes %d", late)
	}
	if preview.Totals.ChargedCents != 8300 {
		t.Fatal(preview.Totals)
	}
	in.ExpectedPreview = preview.Fingerprint
	record, posted, err := f.settlement.Settle(in)
	if err != nil || posted.Fingerprint != preview.Fingerprint {
		t.Fatalf("settle: %v", err)
	}
	history, err := f.settlement.SettlementForSession(f.session.ID)
	if err != nil || len(history.HourBands) != 3 || history.HourBands[0].Heads != 5 || history.HourBands[1].Heads != 6 || history.HourBands[2].Heads != 6 {
		t.Fatalf("history: %+v %v", history, err)
	}
	if _, err = f.settlement.ReverseSettlement(record.ID, "correction", f.admin.ID); err != nil {
		t.Fatal(err)
	}
	assertBalanced(t)
}

func TestHourlyCountWithEarlyLeaverMiddleGuestAndComp(t *testing.T) {
	f := newSettlementFixture(t, 4, 400)
	host := f.member(t, "host")
	comp := f.member(t, "comp")
	count := 4
	in := SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID, ExtraHours: ptrFloat(2), ActualShuttles: &count, Lines: []LineInput{
		{UserID: host.ID, HoursPlayed: []int{1, 2}},
		{UserID: host.ID, GuestName: "Guest", HoursPlayed: []int{2}},
		{UserID: comp.ID, HoursPlayed: []int{1, 2, 3, 4}, Comped: true},
	}}
	record, p, err := f.settlement.Settle(in)
	if err != nil {
		t.Fatal(err)
	}
	// Hour one costs 3100 split two ways. Hour two costs 3100 split three ways.
	// The comped player covers neither of their shares, including both extra hours.
	if got := p.Lines[0].AmountCents; got < 2583 || got > 2584 {
		t.Fatal(p.Lines)
	}
	if got := p.Lines[1].AmountCents; got < 1033 || got > 1034 {
		t.Fatal(p.Lines)
	}
	if p.Lines[2].AmountCents != 0 || p.Totals.ChargedCents-p.Totals.SurplusCents != 11000 {
		t.Fatal(p.Totals)
	}
	for _, hour := range p.HourBands {
		if hour.ShuttleCents != 100 || hour.ShuttleUnits != 1 {
			t.Fatal(hour)
		}
	}
	hostBalance, err := f.ledger.BalanceOfUser(host.ID)
	if err != nil || hostBalance != -p.Totals.ChargedCents {
		t.Fatalf("host balance after settlement = %d, %v", hostBalance, err)
	}
	history, err := f.settlement.SettlementForSession(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range history.Lines {
		if line.GuestName == "Guest" && (len(line.HoursPlayed) != 1 || line.HoursPlayed[0] != 2) {
			t.Fatal(line)
		}
	}
	if _, err = f.settlement.ReverseSettlement(record.ID, "correction", f.admin.ID); err != nil {
		t.Fatal(err)
	}
	hostBalance, err = f.ledger.BalanceOfUser(host.ID)
	if err != nil || hostBalance != 0 {
		t.Fatalf("host balance after reversal = %d, %v", hostBalance, err)
	}
	stock, err := f.ledger.StockPosition(nil)
	if err != nil || stock.Units != 4 || stock.ValueCents != 400 {
		t.Fatalf("stock after reversal: %+v %v", stock, err)
	}
	assertBalanced(t)
}

func TestCountedSettlementSettlesWhatItPreviewed(t *testing.T) {
	f := newSettlementFixture(t, 10, 1200)
	player := f.member(t, "player")
	guestPayer := f.member(t, "guest-payer")
	count := 4
	input := SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID, ActualShuttles: &count,
		Lines: []LineInput{{UserID: player.ID, InBase: true}, {UserID: guestPayer.ID, InBase: true, GuestName: "Guest"}}}
	preview, err := f.settlement.Preview(input)
	if err != nil {
		t.Fatal(err)
	}
	input.ExpectedPreview = preview.Fingerprint
	if _, _, err := f.settlement.Settle(input); err != nil {
		t.Fatalf("previewed counted settlement failed to post: %v", err)
	}
	assertBalanced(t)
}

func TestSettlementPreviewRefusesInactiveSelectedMember(t *testing.T) {
	f := newSettlementFixture(t, 10, 1200)
	member := f.member(t, "former member")
	if _, err := NewUserService("").RemoveMember(member.ID, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	for _, count := range []*int{nil, ptrInt(4)} {
		for _, guestName := range []string{"", "Guest"} {
			_, err := f.settlement.Preview(SettleInput{SessionID: f.session.ID, ActualShuttles: count,
				Lines: []LineInput{{UserID: member.ID, InBase: true, GuestName: guestName}}})
			protocolErrorCode(t, err, string(CodeNotSettleable))
		}
	}
}

func TestSettleRefusesTheSameMemberTwice(t *testing.T) {
	f := newSettlementFixture(t, 10, 1200)
	member := f.member(t, "member")
	for _, count := range []*int{nil, ptrInt(4)} {
		_, err := f.settlement.Preview(SettleInput{SessionID: f.session.ID, ActualShuttles: count,
			Lines: []LineInput{{UserID: member.ID, InBase: true}, {UserID: member.ID, InBase: true}}})
		var ledgerErr *LedgerError
		if !errors.As(err, &ledgerErr) || ledgerErr.Code != CodeNotSettleable {
			t.Fatalf("count %v: expected a duplicate member to be refused, got %v", count, err)
		}
	}
	// Two guests of the same host are separate heads.
	if _, err := f.settlement.Preview(SettleInput{SessionID: f.session.ID, Lines: []LineInput{
		{UserID: member.ID, InBase: true},
		{UserID: member.ID, GuestName: "Sam", InBase: true},
		{UserID: member.ID, GuestName: "Tom", InBase: true},
	}}); err != nil {
		t.Fatalf("guests of one host were refused: %v", err)
	}
}

func ptrInt(v int) *int { return &v }

// Per-hour splits must keep the "at most one cent apart" rule for players who
// played the same hours, as the single band split did.
func TestHourlySplitKeepsEqualAttendanceWithinOneCent(t *testing.T) {
	f := newSettlementFixture(t, 0, 0)
	for _, extra := range []float64{0, 1, 2} {
		in := SettleInput{SessionID: f.session.ID, ExtraHours: ptrFloat(extra), ShuttlesPerHour: ptrFloat(0), PerHour: true}
		hours := []int{1, 2}
		for h := 3; h <= 2+int(extra); h++ {
			hours = append(hours, h)
		}
		for i := 0; i < 7; i++ {
			in.Lines = append(in.Lines, LineInput{UserID: f.member(t, "player").ID, HoursPlayed: hours})
		}
		preview, err := f.settlement.Preview(in)
		if err != nil {
			t.Fatal(err)
		}
		lo, hi := preview.Lines[0].AmountCents, preview.Lines[0].AmountCents
		for _, line := range preview.Lines {
			lo, hi = min(lo, line.AmountCents), max(hi, line.AmountCents)
		}
		if hi-lo > 1 {
			t.Fatalf("%v extra hours: charges spread %d cents: %+v", extra, hi-lo, preview.Lines)
		}
	}
}

// Estimated shuttles are shared by time played, like counted ones, not by
// which hour the rounding happened to put a whole shuttle in.
func TestHourlyEstimatedShuttlesFollowTime(t *testing.T) {
	f := newSettlementFixture(t, 10, 1000)
	stayed := f.member(t, "stayed")
	left := f.member(t, "left")
	preview, err := f.settlement.Preview(SettleInput{SessionID: f.session.ID, ShuttlesPerHour: ptrFloat(0.5), Lines: []LineInput{
		{UserID: stayed.ID, HoursPlayed: []int{1, 2}},
		{UserID: left.ID, HoursPlayed: []int{1}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// One estimated shuttle worth 100 cents over two hours: 50 cents an hour.
	if got := preview.Lines[1].AmountCents; got != 1525 {
		t.Fatalf("early leaver pays %d, want 1525 (half of hour one's court and shuttle)", got)
	}
	if preview.Totals.ShuttleUnits != 1 || preview.Totals.ShuttleCents != 100 {
		t.Fatalf("totals: %+v", preview.Totals)
	}
}

func TestSettlementRechecksMembershipAfterReview(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	member := f.member(t, "departing")
	in := SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID,
		Lines: []LineInput{{UserID: member.ID, InBase: true}}}
	preview, err := f.settlement.Preview(in)
	if err != nil {
		t.Fatal(err)
	}
	in.ExpectedPreview = preview.Fingerprint
	gate := database.DB.Begin()
	defer gate.Rollback()
	var pid int
	if err := gate.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		t.Fatal(err)
	}
	if err := gate.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).First(&member, "id = ?", member.ID).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := f.settlement.Settle(in)
		done <- err
	}()
	foundationWaitForBlocker(t, pid)
	if err := gate.Model(&member).Updates(map[string]any{"membership_status": models.MembershipRemoved, "role": models.RolePending}).Error; err != nil {
		t.Fatal(err)
	}
	if err := gate.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		protocolErrorCode(t, err, string(CodeNotSettleable))
	case <-time.After(5 * time.Second):
		t.Fatal("settlement did not finish after removal")
	}
	if balance, err := f.ledger.BalanceOfUser(member.ID); err != nil || balance != 0 {
		t.Fatalf("removed member balance = %d, err = %v", balance, err)
	}
	if posted, err := f.settlement.LiveSettlementForSession(f.session.ID); err != nil || posted != nil {
		t.Fatalf("settlement posted after removal: %+v, err = %v", posted, err)
	}
	assertBalanced(t)
}
