package services

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services/money"
	"github.com/weekday-masters/backend/internal/utils"
)

// Spec 018: amend and reverse session settlements and shared expenses.

func promoteAdmin(t *testing.T, user *models.User) {
	t.Helper()
	user.Role = models.RoleAdmin
	if err := database.DB.Save(user).Error; err != nil {
		t.Fatal(err)
	}
}

func removeMember(t *testing.T, user models.User) {
	t.Helper()
	if err := database.DB.Model(&models.User{}).Where("id = ?", user.ID).Update("membership_status", models.MembershipRemoved).Error; err != nil {
		t.Fatal(err)
	}
}

func wantLedgerCode(t *testing.T, err error, code LedgerErrorCode) {
	t.Helper()
	var ledgerErr *LedgerError
	if !errors.As(err, &ledgerErr) || ledgerErr.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func loadTxn(t *testing.T, id uuid.UUID) models.Transaction {
	t.Helper()
	var txn models.Transaction
	if err := database.DB.First(&txn, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return txn
}

func notificationsOf(t *testing.T, kind models.NotificationType) []models.Notification {
	t.Helper()
	var out []models.Notification
	if err := database.DB.Where("notification_type = ?", kind).Order("created_at").Find(&out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

// amendFixture is a played session with an extra hour, settled at the wrong
// extra-court rate: the 22 Dec 2026 case the spec starts from.
type amendFixture struct {
	*settlementFixture
	corrector *TransactionCorrector
	notifier  *recordingNotifier
	players   []models.User
	original  *models.Settlement
}

func newAmendFixture(t *testing.T) *amendFixture {
	t.Helper()
	f := newSettlementFixture(t, 12, 5000)
	promoteAdmin(t, &f.admin)
	notifier := f.withNotifier()
	players := []models.User{f.member(t, "hari"), f.member(t, "karthik"), f.member(t, "mia")}
	lines := []LineInput{
		{UserID: players[0].ID, InBase: true, InExtra: true},
		{UserID: players[1].ID, InBase: true, InExtra: true},
		{UserID: players[2].ID, InBase: true},
		{UserID: players[1].ID, GuestName: "Guest", InBase: true},
	}
	actual := 3
	settlement, _, err := f.settlement.Settle(SettleInput{
		SessionID: f.session.ID, SettledBy: f.admin.ID, Lines: lines, ActualShuttles: &actual,
		BaseHours: ptrFloat(2), BaseRateCents: ptrInt64(2500), ExtraHours: ptrFloat(1), ExtraRateCents: ptrInt64(3000), ShuttlesPerHour: ptrFloat(1.5),
	})
	if err != nil {
		t.Fatal(err)
	}
	notifier.reset()
	return &amendFixture{settlementFixture: f, corrector: NewTransactionCorrector(f.ledger), notifier: notifier, players: players, original: settlement}
}

func ptrInt64(v int64) *int64       { return &v }
func ptrFloat64(v float64) *float64 { return &v }

func (f *amendFixture) balance(t *testing.T, user models.User) int64 {
	t.Helper()
	balance, err := f.ledger.BalanceOfUser(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return balance
}

func (f *amendFixture) seed(t *testing.T, transactionID uuid.UUID) SettlementAmendInput {
	t.Helper()
	seed, err := f.corrector.Seed(transactionID)
	if err != nil {
		t.Fatal(err)
	}
	if seed.Settlement == nil {
		t.Fatal("no settlement seed")
	}
	return seed.Settlement.Input
}

// amend previews then confirms, as the form does.
func (f *amendFixture) amend(t *testing.T, transactionID uuid.UUID, in SettlementAmendInput, reason string) (*AmendPreview, *AmendResult) {
	t.Helper()
	preview, err := f.corrector.Preview(transactionID, AmendRequest{Settlement: &in}, &f.admin)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	result, err := f.corrector.Amend(transactionID, AmendRequest{Settlement: &in, Reason: reason, RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
	if err != nil {
		t.Fatalf("amend: %v", err)
	}
	return preview, result
}

func liveSettlement(t *testing.T, sessionID uuid.UUID) *models.Settlement {
	t.Helper()
	var s models.Settlement
	if err := database.DB.Preload("Lines").Where("session_id = ? AND reversed_at IS NULL", sessionID).First(&s).Error; err != nil {
		t.Fatal(err)
	}
	return &s
}

func TestAmendSettlementCorrectsTheExtraHourRate(t *testing.T) {
	f := newAmendFixture(t)
	originalTxn := loadTxn(t, f.original.TransactionID)
	before := map[uuid.UUID]int64{}
	for _, p := range f.players {
		before[p.ID] = f.balance(t, p)
	}

	in := f.seed(t, f.original.TransactionID)
	if in.ExtraRateCents == nil || *in.ExtraRateCents != 3000 || in.ActualShuttles == nil || *in.ActualShuttles != 3 || len(in.Lines) != 4 {
		t.Fatalf("seed does not hold the recorded values: %+v", in)
	}
	in.ExtraRateCents = ptrInt64(2900)

	countBefore := transactionCount(t)
	preview, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if transactionCount(t) != countBefore {
		t.Fatal("preview wrote transactions")
	}
	if preview.OldTotalCents-preview.NewTotalCents != 100 || preview.Title != "Tuesday Social" || len(preview.Changes) != 3 {
		t.Fatalf("preview totals or changes wrong: %+v", preview)
	}
	if preview.Assets.Before.CourtCreditCents+100 != preview.Assets.After.CourtCreditCents || preview.Assets.Before.ShuttleValueCents != preview.Assets.After.ShuttleValueCents {
		t.Fatalf("asset effect wrong: %+v", preview.Assets)
	}

	result, err := f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &in, Reason: "  Venue charged $29/h for the extra court.  ", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	assertBalanced(t)

	reversal, replacement := loadTxn(t, result.Reversal.ID), loadTxn(t, result.Replacement.ID)
	if reversal.ReversesTransactionID == nil || *reversal.ReversesTransactionID != originalTxn.ID || reversal.CorrectionReason != "Venue charged $29/h for the extra court." {
		t.Fatalf("reversal links or reason wrong: %+v", reversal)
	}
	if replacement.CorrectsTransactionID == nil || *replacement.CorrectsTransactionID != originalTxn.ID || replacement.CorrectionReason != reversal.CorrectionReason {
		t.Fatalf("replacement links or reason wrong: %+v", replacement)
	}
	if !reversal.OccurredAt.Equal(originalTxn.OccurredAt) || !replacement.OccurredAt.Equal(originalTxn.OccurredAt) {
		t.Fatalf("dates: original %v reversal %v replacement %v", originalTxn.OccurredAt, reversal.OccurredAt, replacement.OccurredAt)
	}
	if reversal.MoneyOperationID == nil || replacement.MoneyOperationID == nil || *reversal.MoneyOperationID != *replacement.MoneyOperationID ||
		*reversal.OperationStep != 0 || *replacement.OperationStep != 1 {
		t.Fatal("amend is not one money operation with steps 0 and 1")
	}

	var old models.Settlement
	if err := database.DB.First(&old, "id = ?", f.original.ID).Error; err != nil || old.ReversedAt == nil || old.ReversedBy == nil {
		t.Fatalf("old settlement still live: %+v %v", old, err)
	}
	live := liveSettlement(t, f.session.ID)
	if live.TransactionID != replacement.ID || live.ExtraRateCents != 2900 || live.ActualShuttles == nil || *live.ActualShuttles != 3 {
		t.Fatalf("live settlement wrong: %+v", live)
	}
	var change int64
	for _, ch := range preview.Changes {
		after := f.balance(t, models.User{ID: ch.UserID})
		if after-before[ch.UserID] != ch.OldCents-ch.NewCents {
			t.Fatalf("%s balance moved %d, preview said %d", ch.MemberName, after-before[ch.UserID], ch.OldCents-ch.NewCents)
		}
		change += ch.OldCents - ch.NewCents
	}
	if change != 100 {
		t.Fatalf("members refunded %d, want the 100 overcharged", change)
	}

	// A replacement can be amended again; the original cannot.
	_, err = f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	wantLedgerCode(t, err, CodeNotCurrent)
	again := f.seed(t, replacement.ID)
	if *again.ExtraRateCents != 2900 {
		t.Fatalf("second amend does not start from the replacement: %+v", again)
	}
	again.BaseRateCents = ptrInt64(2400)
	f.amend(t, replacement.ID, again, "Base rate also wrong")
	assertBalanced(t)
}

func TestAmendSettlementNoticesGoOnlyToChangedMembers(t *testing.T) {
	f := newAmendFixture(t)
	in := f.seed(t, f.original.TransactionID)
	// Only the extra hour changes, so Mia (standard hours only) is unchanged.
	in.ExtraRateCents = ptrInt64(2900)
	f.amend(t, f.original.TransactionID, in, "Venue charged $29/h")

	if f.notifier.countFor(f.players[2].ID) != 0 {
		t.Fatal("an unchanged member was notified")
	}
	for _, p := range f.players[:2] {
		if f.notifier.countFor(p.ID) != 1 || f.notifier.typeFor(p.ID) != models.NotificationTransactionAmended {
			t.Fatalf("%s: want one transaction_amended notice, got %d of %s", p.Name, f.notifier.countFor(p.ID), f.notifier.typeFor(p.ID))
		}
	}
	notices := notificationsOf(t, models.NotificationTransactionAmended)
	if len(notices) != 2 {
		t.Fatalf("notices = %d", len(notices))
	}
	for _, n := range notices {
		if n.Title != "Tuesday Social amended" || !strings.Contains(n.Body, "Your share $") || !strings.Contains(n.Body, "→") || !strings.HasSuffix(n.Body, "Reason: Venue charged $29/h") {
			t.Fatalf("notice copy: %q / %q", n.Title, n.Body)
		}
		dest := WithNotificationNavigation(n).DestinationPath
		if !strings.HasPrefix(dest, "/sessions/"+f.session.ID.String()+"/settlement") {
			t.Fatalf("destination %q", dest)
		}
	}
	// The three charge notices are the original settlement's.
	if len(notificationsOf(t, models.NotificationSessionChargeReversed)) != 0 || len(notificationsOf(t, models.NotificationSessionCharge)) != 3 {
		t.Fatal("an amend sent reversal or new charge notices")
	}
}

func TestAmendSettlementAddsAndRemovesMembers(t *testing.T) {
	f := newAmendFixture(t)
	newcomer := f.member(t, "newcomer")
	in := f.seed(t, f.original.TransactionID)
	// Mia did not play after all; the newcomer did.
	in.Lines = []LineInput{in.Lines[0], in.Lines[1], {UserID: newcomer.ID, InBase: true}, in.Lines[3]}
	preview, _ := f.amend(t, f.original.TransactionID, in, "Wrong player recorded")
	var mia, added *AmendChange
	for i := range preview.Changes {
		switch preview.Changes[i].UserID {
		case f.players[2].ID:
			mia = &preview.Changes[i]
		case newcomer.ID:
			added = &preview.Changes[i]
		}
	}
	if mia == nil || mia.NewCents != 0 || mia.OldCents == 0 || added == nil || added.OldCents != 0 || added.NewCents == 0 {
		t.Fatalf("added or removed member missing from changes: %+v", preview.Changes)
	}
	if f.notifier.countFor(f.players[2].ID) != 1 || f.notifier.countFor(newcomer.ID) != 1 {
		t.Fatal("added and removed members get a notice with $0 on one side")
	}

	// Mia still finds the chain in her ledger, at $0, with her old amount in history.
	activity, _, err := f.ledger.Activity(LedgerHistoryFilter{UserID: &f.players[2].ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var game *LedgerGameView
	for _, a := range activity {
		if a.Game != nil && a.Game.SessionID == f.session.ID {
			game = a.Game
		}
	}
	if game == nil || !game.Amended || game.Reversed || len(game.History) != 1 || game.History[0].Action != "amended" {
		t.Fatalf("removed member's ledger lacks the amended chain: %+v", game)
	}
	for _, share := range game.Shares {
		if *share.UserID == f.players[2].ID && (share.ChargeCents != 0 || !share.Former) {
			t.Fatalf("removed member share = %+v, want $0 and former", share)
		}
		if *share.UserID != f.players[2].ID && share.Former {
			t.Fatalf("a member on the current version is marked former: %+v", share)
		}
	}
	found := false
	for _, ch := range game.History[0].Changes {
		if ch.UserID == f.players[2].ID && ch.OldCents == mia.OldCents && ch.NewCents == 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("history lacks the removed member's old amount: %+v", game.History[0].Changes)
	}
}

func TestAmendSettlementRemovedMemberRules(t *testing.T) {
	f := newAmendFixture(t)
	outsider := f.member(t, "outsider")
	removeMember(t, f.players[2])
	removeMember(t, outsider)

	in := f.seed(t, f.original.TransactionID)
	in.Lines = append(in.Lines, LineInput{UserID: outsider.ID, InBase: true})
	_, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	wantLedgerCode(t, err, CodeNotSettleable)

	// A removed member who was on the original may stay.
	in = f.seed(t, f.original.TransactionID)
	in.ExtraRateCents = ptrInt64(2900)
	f.amend(t, f.original.TransactionID, in, "Rate fix with a member since removed")
	assertBalanced(t)
}

func TestAmendSettlementRefusals(t *testing.T) {
	f := newAmendFixture(t)
	in := f.seed(t, f.original.TransactionID)

	_, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	wantLedgerCode(t, err, CodeNoChange)

	// The same lines in another order are still no change.
	reordered := in
	reordered.Lines = append([]LineInput(nil), in.Lines...)
	slices.Reverse(reordered.Lines)
	_, err = f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &reordered}, &f.admin)
	wantLedgerCode(t, err, CodeNoChange)

	// Base hours and shuttles per hour come from the recorded settlement.
	changedBase := in
	changedBase.BaseHours = ptrFloat64(*in.BaseHours + 1)
	_, err = f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &changedBase}, &f.admin)
	wantLedgerCode(t, err, CodeFixedFieldChanged)
	changedShuttles := in
	changedShuttles.ShuttlesPerHour = ptrFloat64(*in.ShuttlesPerHour + 1)
	_, err = f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &changedShuttles}, &f.admin)
	wantLedgerCode(t, err, CodeFixedFieldChanged)

	in.ExtraRateCents = ptrInt64(2900)
	preview, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"", "   ", "bad\x00reason", strings.Repeat("x", 1001)} {
		_, err := f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &in, Reason: reason, RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
		wantLedgerCode(t, err, CodeReasonRequired)
	}
	// A newline is allowed in a reason.
	if _, err := validateCorrectionReason("line one\nline two"); err != nil {
		t.Fatal(err)
	}

	// A preview of different inputs does not authorise these ones.
	other := in
	other.ExtraRateCents = ptrInt64(2800)
	_, err = f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &other, Reason: "r", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
	wantLedgerCode(t, err, CodeStalePreview)
	_, err = f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &in, Reason: "r", RequestID: uuid.New()}, &f.admin)
	wantLedgerCode(t, err, CodeStalePreview)

	// State that changes the figures makes the preview stale: a new tube changes
	// the stock left behind.
	if _, err := f.ledger.RecordShuttlePurchase(AssetPurchaseInput{AmountCents: 6000, Units: 12, Description: "tube", CreatedBy: f.admin.ID}); err != nil {
		t.Fatal(err)
	}
	_, err = f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &in, Reason: "r", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
	wantLedgerCode(t, err, CodeStalePreview)
	if live := liveSettlement(t, f.session.ID); live.ID != f.original.ID {
		t.Fatal("a refused amend changed the settlement")
	}

	// Non-admins are refused.
	player := f.players[0]
	_, err = f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &player)
	wantLedgerCode(t, err, "forbidden")

	// A cancelled session cannot be amended.
	if err := database.DB.Model(&models.Session{}).Where("id = ?", f.session.ID).Update("status", models.SessionStatusCancelled).Error; err != nil {
		t.Fatal(err)
	}
	_, err = f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	wantLedgerCode(t, err, CodeNotSettleable)
	seed, err := f.corrector.Seed(f.original.TransactionID)
	if err != nil || seed.Actionable {
		t.Fatalf("cancelled session seed actionable: %+v %v", seed, err)
	}
	assertBalanced(t)
}

func TestAmendSettlementRetryReturnsTheFirstResult(t *testing.T) {
	f := newAmendFixture(t)
	in := f.seed(t, f.original.TransactionID)
	in.ExtraRateCents = ptrInt64(2900)
	preview, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	req := AmendRequest{Settlement: &in, Reason: "Venue rate", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}
	first, err := f.corrector.Amend(f.original.TransactionID, req, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	count := transactionCount(t)
	second, err := f.corrector.Amend(f.original.TransactionID, req, &f.admin)
	if err != nil {
		t.Fatalf("identical retry refused: %v", err)
	}
	if first.Replacement.ID != second.Replacement.ID || first.Reversal.ID != second.Reversal.ID || transactionCount(t) != count {
		t.Fatal("retry posted again")
	}
	req.Reason = "Different reason"
	_, err = f.corrector.Amend(f.original.TransactionID, req, &f.admin)
	wantLedgerCode(t, err, "request_conflict")
}

func TestConcurrentAmendsProduceOneSuccess(t *testing.T) {
	f := newAmendFixture(t)
	in := f.seed(t, f.original.TransactionID)
	in.ExtraRateCents = ptrInt64(2900)
	preview, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	const attempts = 8
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	start := make(chan struct{})
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			local := in
			_, errs[i] = f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &local, Reason: "race", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
		}(i)
	}
	close(start)
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
			continue
		}
		wantLedgerCode(t, err, CodeNotCurrent)
	}
	if successes != 1 {
		t.Fatalf("successes = %d, want exactly 1", successes)
	}
	var live int64
	if err := database.DB.Model(&models.Settlement{}).Where("session_id = ? AND reversed_at IS NULL", f.session.ID).Count(&live).Error; err != nil || live != 1 {
		t.Fatalf("live settlements = %d: %v", live, err)
	}
	assertBalanced(t)
}

func TestReverseSettlementThroughTheCorrector(t *testing.T) {
	f := newAmendFixture(t)
	originalTxn := loadTxn(t, f.original.TransactionID)
	_, err := f.corrector.Reverse(f.original.TransactionID, "", uuid.New(), &f.admin)
	wantLedgerCode(t, err, CodeReasonRequired)

	requestID := uuid.New()
	reversal, err := f.corrector.Reverse(f.original.TransactionID, "Session did not happen", requestID, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	assertBalanced(t)
	if !reversal.OccurredAt.Equal(originalTxn.OccurredAt) || reversal.CorrectionReason != "Session did not happen" {
		t.Fatalf("reversal date or reason: %+v", reversal)
	}
	var live int64
	if err := database.DB.Model(&models.Settlement{}).Where("session_id = ? AND reversed_at IS NULL", f.session.ID).Count(&live).Error; err != nil || live != 0 {
		t.Fatal("session is still settled")
	}
	// A retry returns the same reversal.
	again, err := f.corrector.Reverse(f.original.TransactionID, "Session did not happen", requestID, &f.admin)
	if err != nil || again.ID != reversal.ID {
		t.Fatalf("retry: %+v %v", again, err)
	}
	_, err = f.corrector.Reverse(f.original.TransactionID, "again", uuid.New(), &f.admin)
	wantLedgerCode(t, err, CodeNotCurrent)
	_, err = f.corrector.Reverse(reversal.ID, "undo", uuid.New(), &f.admin)
	wantLedgerCode(t, err, CodeNotCorrectable)

	// Plain reversal keeps its notice, with the reason added.
	notices := notificationsOf(t, models.NotificationSessionChargeReversed)
	if len(notices) != 3 {
		t.Fatalf("reversal notices = %d, want one per charged member", len(notices))
	}
	for _, n := range notices {
		if !strings.Contains(n.Body, "Reason: Session did not happen") {
			t.Fatalf("reason missing from %q", n.Body)
		}
	}

	// The session can be settled again with the normal form.
	if _, _, err := f.settlement.Settle(SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID, Lines: []LineInput{{UserID: f.players[0].ID, InBase: true}}}); err != nil {
		t.Fatal(err)
	}
}

func TestReversalsAreDatedAtTheOriginal(t *testing.T) {
	ls, admin, account := newLedger(t)
	// Postgres keeps microseconds, so compare at the precision it stores.
	occurred := utils.NowInSydney().AddDate(0, 0, -20).Truncate(time.Microsecond)
	bank := clubAccount(t, ls, models.AccountKindBank)
	original, err := ls.Post(PostInput{Kind: models.TxnPlayerTopup, OccurredAt: occurred, CreatedBy: admin.ID, Description: "transfer",
		Movements: []Movement{{AccountID: bank, AmountCents: 5000}, {AccountID: account, AmountCents: 5000}}})
	if err != nil {
		t.Fatal(err)
	}
	reversal, err := ls.ReverseTransaction(original.ID, "wrong member", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reversal.OccurredAt.Equal(original.OccurredAt) {
		t.Fatalf("reversal dated %v, want the original's %v", reversal.OccurredAt, original.OccurredAt)
	}
	if time.Since(reversal.CreatedAt) > time.Minute {
		t.Fatal("recording time should still be now")
	}
}

func TestTransactionsWithoutAHandlerAreRefused(t *testing.T) {
	f := newAmendFixture(t)
	txn, err := f.ledger.RecordWithdrawal(CashInput{UserID: f.players[0].ID, AmountCents: 1000, CreatedBy: f.admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.corrector.Seed(txn.ID)
	wantLedgerCode(t, err, CodeNotCorrectable)
	_, err = f.corrector.Reverse(txn.ID, "typo", uuid.New(), &f.admin)
	wantLedgerCode(t, err, CodeNotCorrectable)
	_, err = f.corrector.Seed(uuid.New())
	wantLedgerCode(t, err, "not_found")
}

// --- shuttle valuation -----------------------------------------------------

func TestAmendShuttleValuer(t *testing.T) {
	// The original took 3 shuttles worth 1250; after its reversal the bag holds
	// 20 worth 7000.
	after := money.Stock{Units: 20, ValueCents: 7000}
	cases := []struct {
		name  string
		units int
		value int64
	}{
		{"unchanged keeps the recorded value", 3, 1250},
		{"fewer rounds half up", 1, 417},
		{"zero is zero", 0, 0},
		{"more adds the extra at the post-reversal average", 5, 1250 + 700},
		{"everything takes all the value", 20, 7000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value, remaining, err := amendShuttleValuer(after, 3, 1250)(tc.units)
			if err != nil {
				t.Fatal(err)
			}
			if value != tc.value || remaining.Units != after.Units-tc.units || remaining.ValueCents != after.ValueCents-tc.value {
				t.Fatalf("value %d remaining %+v", value, remaining)
			}
		})
	}
	if _, _, err := amendShuttleValuer(after, 3, 1250)(21); err == nil {
		t.Fatal("more than the bag holds was accepted")
	}
	if _, _, err := amendShuttleValuer(after, 3, 1250)(-1); err == nil {
		t.Fatal("negative count accepted")
	}
	// A bag that cannot cover the recorded value is never driven negative.
	value, remaining, err := amendShuttleValuer(money.Stock{Units: 4, ValueCents: 100}, 3, 1250)(3)
	if err != nil || value != 100 || remaining.ValueCents != 0 {
		t.Fatalf("guard: %d %+v %v", value, remaining, err)
	}
}

func TestAmendSettlementShuttleValueEndToEnd(t *testing.T) {
	f := newAmendFixture(t) // 12 shuttles for $50; the original took 3, worth 1250
	if f.original.ShuttleCents() != 1250 {
		t.Fatalf("original shuttle value %d", f.original.ShuttleCents())
	}
	// Dearer stock arrives, so today's average differs from what was recorded.
	if _, err := f.ledger.RecordShuttlePurchase(AssetPurchaseInput{AmountCents: 9000, Units: 12, Description: "dear tube", CreatedBy: f.admin.ID}); err != nil {
		t.Fatal(err)
	}

	in := f.seed(t, f.original.TransactionID)
	in.ExtraRateCents = ptrInt64(2900) // shuttle count unchanged
	preview, result := f.amend(t, f.original.TransactionID, in, "rate")
	if preview.SettlementPreview.Totals.ShuttleCents != 1250 {
		t.Fatalf("unchanged usage recosted to %d", preview.SettlementPreview.Totals.ShuttleCents)
	}

	in = f.seed(t, result.Replacement.ID)
	one := 1
	in.ActualShuttles = &one
	preview, result = f.amend(t, result.Replacement.ID, in, "only one shuttle")
	if preview.SettlementPreview.Totals.ShuttleCents != 417 || preview.Assets.After.ShuttleUnits != preview.Assets.Before.ShuttleUnits+2 {
		t.Fatalf("fewer shuttles: %+v / %+v", preview.SettlementPreview.Totals, preview.Assets)
	}
	assertBalanced(t)

	// Stock now: 23 shuttles; after reversing the 1 (417), the bag holds 24.
	stock, err := f.ledger.StockPosition(nil)
	if err != nil {
		t.Fatal(err)
	}
	afterReversal := stock.Add(1, 417)
	in = f.seed(t, result.Replacement.ID)
	four := 4
	in.ActualShuttles = &four
	extra, _, err := afterReversal.Consume(3)
	if err != nil {
		t.Fatal(err)
	}
	preview, _ = f.amend(t, result.Replacement.ID, in, "four shuttles")
	if preview.SettlementPreview.Totals.ShuttleCents != 417+extra {
		t.Fatalf("more shuttles valued %d, want %d", preview.SettlementPreview.Totals.ShuttleCents, 417+extra)
	}
	assertBalanced(t)

	// The stock check runs after the reversal: the whole bag is available.
	in = f.seed(t, liveSettlement(t, f.session.ID).TransactionID)
	tooMany := stock.Units + 1 + 3 + 1
	in.ActualShuttles = &tooMany
	_, err = f.corrector.Preview(liveSettlement(t, f.session.ID).TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	wantLedgerCode(t, err, CodeShuttleStockShort)
}

func TestAmendLegacySettlementBecomesActualCount(t *testing.T) {
	f := newSettlementFixture(t, 24, 10000)
	promoteAdmin(t, &f.admin)
	p := f.member(t, "legacy")
	legacy, _, err := f.settlement.Settle(SettleInput{SessionID: f.session.ID, SettledBy: f.admin.ID, Lines: []LineInput{{UserID: p.ID, InBase: true}},
		BaseHours: ptrFloat(2), BaseRateCents: ptrInt64(2500), ShuttlesPerHour: ptrFloat(3)})
	if err != nil {
		t.Fatal(err)
	}
	corrector := NewTransactionCorrector(f.ledger)
	seed, err := corrector.Seed(legacy.TransactionID)
	if err != nil {
		t.Fatal(err)
	}
	in := seed.Settlement.Input
	if in.ActualShuttles == nil || *in.ActualShuttles != 6 || !seed.Actionable {
		t.Fatalf("legacy seed count: %+v", in)
	}
	in.BaseRateCents = ptrInt64(2400)
	preview, err := corrector.Preview(legacy.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := corrector.Amend(legacy.TransactionID, AmendRequest{Settlement: &in, Reason: "rate", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin); err != nil {
		t.Fatal(err)
	}
	live := liveSettlement(t, f.session.ID)
	if live.ActualShuttles == nil || *live.ActualShuttles != 6 || live.ShuttleCents() != legacy.ShuttleCents() {
		t.Fatalf("legacy amend did not keep the value or become actual-count: %+v", live)
	}
	assertBalanced(t)
}

// --- shared expenses ---------------------------------------------------------

type expenseAmendFixture struct {
	*sharedExpenseFixture
	corrector *TransactionCorrector
}

func newExpenseAmendFixture(t *testing.T) *expenseAmendFixture {
	f := newSharedExpenseFixture(t)
	f.ledger.notifier = f.notifier
	return &expenseAmendFixture{sharedExpenseFixture: f, corrector: NewTransactionCorrector(f.ledger)}
}

func (f *expenseAmendFixture) seed(t *testing.T, id uuid.UUID) SharedExpenseInput {
	t.Helper()
	seed, err := f.corrector.Seed(id)
	if err != nil {
		t.Fatal(err)
	}
	if seed.Expense == nil {
		t.Fatal("no expense seed")
	}
	return seed.Expense.Input.input()
}

func (f *expenseAmendFixture) amend(t *testing.T, id uuid.UUID, in SharedExpenseInput, reason string) (*AmendPreview, *AmendResult) {
	t.Helper()
	preview, err := f.corrector.Preview(id, AmendRequest{Expense: &in}, &f.admin)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	result, err := f.corrector.Amend(id, AmendRequest{Expense: &in, Reason: reason, RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin)
	if err != nil {
		t.Fatalf("amend: %v", err)
	}
	return preview, result
}

func TestAmendSharedExpenseChangesTotalAndPayer(t *testing.T) {
	f := newExpenseAmendFixture(t)
	payer, a, b := f.members[0], f.members[1], f.members[2]
	original := f.confirm(t, equalExpense(&payer.ID, 3000, payer, a, b))
	f.notifier.reset()

	in := f.seed(t, original.ID)
	if in.TotalCents != 3000 || in.PayerUserID == nil || *in.PayerUserID != payer.ID || len(in.Participants) != 3 {
		t.Fatalf("seed: %+v", in)
	}
	in.TotalCents = 3600
	in.PayerUserID = nil // the club bank paid
	preview, result := f.amend(t, original.ID, in, "Bank card paid, and the bill was $36")
	assertBalanced(t)
	if preview.OldTotalCents != 3000 || preview.NewTotalCents != 3600 || preview.ExpensePreview == nil || preview.Title != "Dinner" {
		t.Fatalf("preview: %+v", preview)
	}
	for _, ch := range preview.Changes {
		if ch.OldCents != 1000 || ch.NewCents != 1200 {
			t.Fatalf("share change %+v", ch)
		}
		if ch.UserID == payer.ID && (ch.OldPaidCents != 3000 || ch.NewPaidCents != 0) {
			t.Fatalf("payer change %+v", ch)
		}
	}
	if f.balance(t, payer) != -1200 || f.balance(t, a) != -1200 {
		t.Fatalf("balances %d %d", f.balance(t, payer), f.balance(t, a))
	}
	if f.bank(t) != -3600 {
		t.Fatalf("bank %d", f.bank(t))
	}
	originalTxn := loadTxn(t, original.ID)
	if !result.Reversal.OccurredAt.Equal(originalTxn.OccurredAt) || !result.Replacement.OccurredAt.Equal(originalTxn.OccurredAt) {
		t.Fatal("an unchanged date must keep the original's occurred_at")
	}
	// One amended notice per changed member, and nothing else.
	if len(notificationsOf(t, models.NotificationTransactionAmended)) != 3 || f.notifier.countFor(a.ID) != 1 || f.notifier.typeFor(a.ID) != models.NotificationTransactionAmended {
		t.Fatal("amended notices wrong")
	}
	for _, n := range notificationsOf(t, models.NotificationTransactionAmended) {
		if n.Title != "Dinner amended" || WithNotificationNavigation(n).DestinationPath != "/money" {
			t.Fatalf("notice %q -> %s", n.Title, WithNotificationNavigation(n).DestinationPath)
		}
		if n.UserID == payer.ID && !strings.Contains(n.Body, "Paid $30.00 → $0.00") {
			t.Fatalf("payer notice %q", n.Body)
		}
	}

	// The replacement stored its own inputs, so the next amend starts from them.
	next := f.seed(t, result.Replacement.ID)
	if next.TotalCents != 3600 || next.PayerUserID != nil {
		t.Fatalf("second seed: %+v", next)
	}
	// A description-only change is a change.
	next.Description = "Team dinner"
	_, second := f.amend(t, result.Replacement.ID, next, "Name")
	if second.Replacement.Description != "Team dinner" {
		t.Fatal("description not amended")
	}
	assertBalanced(t)
}

func TestAmendSharedExpenseDateAndRefusals(t *testing.T) {
	f := newExpenseAmendFixture(t)
	a, b := f.members[0], f.members[1]
	original := f.confirm(t, equalExpense(nil, 2000, a, b))
	in := f.seed(t, original.ID)

	_, err := f.corrector.Preview(original.ID, AmendRequest{Expense: &in}, &f.admin)
	wantLedgerCode(t, err, CodeNoChange)

	in.OccurredOn = utils.NowInSydney().AddDate(0, 0, -3).Format("2006-01-02")
	_, result := f.amend(t, original.ID, in, "Wrong date")
	wantDay := in.OccurredOn
	if got := result.Replacement.OccurredAt.In(utils.SydneyLocation).Format("2006-01-02"); got != wantDay {
		t.Fatalf("replacement dated %s, want %s", got, wantDay)
	}
	originalTxn := loadTxn(t, original.ID)
	if !result.Reversal.OccurredAt.Equal(originalTxn.OccurredAt) {
		t.Fatal("reversal must keep the original's date")
	}

	// Removed members: one on the original may stay with an unchanged amount;
	// changing their amount is refused; a new one may not be added.
	outsider := f.members[3]
	removeMember(t, a)
	removeMember(t, outsider)
	next := f.seed(t, result.Replacement.ID)
	next.TotalCents = 2200
	_, err = f.corrector.Preview(result.Replacement.ID, AmendRequest{Expense: &next}, &f.admin)
	wantLedgerCode(t, err, CodeRemovedMemberChanged)
	next = f.seed(t, result.Replacement.ID)
	next.Description = "Dinner, renamed"
	f.amend(t, result.Replacement.ID, next, "Name")
	next = f.seed(t, liveExpense(t, original.ID).ID)
	next.Participants = append(next.Participants, SharedExpenseParticipant{UserID: outsider.ID})
	_, err = f.corrector.Preview(liveExpense(t, original.ID).ID, AmendRequest{Expense: &next}, &f.admin)
	wantLedgerCode(t, err, CodeNotSettleable)
	assertBalanced(t)
}

// liveExpense follows a chain from its original to the current version.
func liveExpense(t *testing.T, id uuid.UUID) models.Transaction {
	t.Helper()
	chain, err := loadChainFor(database.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	return *chain.last()
}

func TestReverseSharedExpenseThroughTheCorrector(t *testing.T) {
	f := newExpenseAmendFixture(t)
	payer, a := f.members[0], f.members[1]
	original := f.confirm(t, equalExpense(&payer.ID, 1000, payer, a))
	f.notifier.reset()
	reversal, err := f.corrector.Reverse(original.ID, "Never happened", uuid.New(), &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	assertBalanced(t)
	if f.balance(t, payer) != 0 || f.balance(t, a) != 0 {
		t.Fatal("reversal left balances")
	}
	if !reversal.OccurredAt.Equal(loadTxn(t, original.ID).OccurredAt) || reversal.CorrectionReason != "Never happened" {
		t.Fatalf("reversal: %+v", reversal)
	}
	var notices []models.Notification
	if err := database.DB.Where("title = ?", "Shared expense reversed").Find(&notices).Error; err != nil || len(notices) != 2 {
		t.Fatalf("reversal notices = %d: %v", len(notices), err)
	}
	for _, n := range notices {
		if !strings.Contains(n.Body, "Reason: Never happened") {
			t.Fatalf("reason missing: %q", n.Body)
		}
	}
	in := equalExpense(nil, 500, a)
	_, err = f.corrector.Preview(original.ID, AmendRequest{Expense: &in}, &f.admin)
	wantLedgerCode(t, err, CodeNotCurrent)
}

func TestExpenseActivityGroupsSharesAndHistory(t *testing.T) {
	f := newExpenseAmendFixture(t)
	payer, a, b, outsider := f.members[0], f.members[1], f.members[2], f.members[3]
	// The payer is not splitting: their share is $0 and they paid the total.
	original := f.confirm(t, equalExpense(&payer.ID, 2000, a, b))
	in := f.seed(t, original.ID)
	in.TotalCents = 2400
	_, result := f.amend(t, original.ID, in, "Forgot the drinks")

	activity, total, err := f.ledger.Activity(LedgerHistoryFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || activity[0].Expense == nil {
		t.Fatalf("want one grouped expense row, got %d: %+v", total, activity)
	}
	expense := activity[0].Expense
	if expense.TransactionID != result.Replacement.ID || !expense.Amended || expense.Reversed || expense.Reason != "Forgot the drinks" ||
		!expense.SharesAvailable || expense.TotalCents != 2400 || expense.SplitMethod != SplitEqual || expense.Category != "food" ||
		expense.Payer.UserID == nil || *expense.Payer.UserID != payer.ID || expense.Payer.Bank {
		t.Fatalf("expense row: %+v", expense)
	}
	if len(expense.History) != 1 || expense.History[0].Action != "amended" || expense.History[0].OldTotalCents != 2000 ||
		expense.History[0].NewTotalCents == nil || *expense.History[0].NewTotalCents != 2400 || expense.History[0].ActorName == "" {
		t.Fatalf("history: %+v", expense.History)
	}
	for _, share := range expense.Shares {
		switch *share.UserID {
		case payer.ID:
			if share.ShareCents != 0 || share.PaidCents != 2400 || share.AmountCents != 2400 || share.BalanceAfterCents != 2400 {
				t.Fatalf("payer share %+v", share)
			}
		case a.ID, b.ID:
			if share.ShareCents != 1200 || share.AmountCents != -1200 || share.BalanceAfterCents != -1200 {
				t.Fatalf("member share %+v", share)
			}
		}
	}
	// My ledger: members on it see it; others do not.
	mine, count, err := f.ledger.Activity(LedgerHistoryFilter{UserID: &payer.ID, Limit: 50})
	if err != nil || count != 1 || mine[0].Expense == nil {
		t.Fatalf("payer's ledger: %d %v", count, err)
	}
	_, count, err = f.ledger.Activity(LedgerHistoryFilter{UserID: &outsider.ID, Limit: 50})
	if err != nil || count != 0 {
		t.Fatalf("outsider sees %d rows: %v", count, err)
	}

	// Reversed: grey label, history newest first.
	if _, err := f.corrector.Reverse(result.Replacement.ID, "Duplicate", uuid.New(), &f.admin); err != nil {
		t.Fatal(err)
	}
	activity, total, err = f.ledger.Activity(LedgerHistoryFilter{Limit: 50})
	if err != nil || total != 1 {
		t.Fatalf("after reversal %d rows: %v", total, err)
	}
	expense = activity[0].Expense
	if !expense.Reversed || len(expense.History) != 2 || expense.History[0].Action != "reversed" || expense.History[0].NewTotalCents != nil || expense.Reason != "Duplicate" {
		t.Fatalf("reversed row: %+v", expense)
	}
}

func TestExpenseActivityWithoutStoredInputsShowsNetAmounts(t *testing.T) {
	f := newExpenseAmendFixture(t)
	a, b := f.members[0], f.members[1]
	accountA, _ := f.ledger.PlayerAccountID(a.ID)
	accountB, _ := f.ledger.PlayerAccountID(b.ID)
	txn, err := f.ledger.Post(PostInput{Kind: models.TxnSharedExpense, Description: "Coffee run", CreatedBy: f.admin.ID,
		Movements: []Movement{{AccountID: accountA, AmountCents: 700}, {AccountID: accountB, AmountCents: -700}}})
	if err != nil {
		t.Fatal(err)
	}
	activity, _, err := f.ledger.Activity(LedgerHistoryFilter{Limit: 50})
	if err != nil || len(activity) != 1 || activity[0].Expense == nil {
		t.Fatalf("activity: %+v %v", activity, err)
	}
	expense := activity[0].Expense
	if expense.SharesAvailable || expense.Category != "coffee" {
		t.Fatalf("legacy expense: %+v", expense)
	}
	for _, share := range expense.Shares {
		if share.ShareCents != 0 || share.PaidCents != 0 || (share.AmountCents != 700 && share.AmountCents != -700) {
			t.Fatalf("share %+v", share)
		}
	}
	seed, err := f.corrector.Seed(txn.ID)
	if err != nil || !seed.Expense.FromLedger || seed.Expense.Input.SplitMethod != SplitExact || seed.Expense.Input.TotalCents != 700 {
		t.Fatalf("ledger seed: %+v %v", seed, err)
	}
}

func TestSettlementViewShowsTheChain(t *testing.T) {
	f := newAmendFixture(t)
	in := f.seed(t, f.original.TransactionID)
	in.ExtraRateCents = ptrInt64(2900)
	_, result := f.amend(t, f.original.TransactionID, in, "Venue rate")
	view, err := f.settlement.SettlementForSession(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.TransactionID == nil || *view.TransactionID != result.Replacement.ID || !view.Amended || view.Reason != "Venue rate" ||
		len(view.History) != 1 || view.History[0].Action != "amended" || len(view.History[0].Changes) != 2 {
		t.Fatalf("settlement view: %+v", view)
	}
}

// --- review fixes ------------------------------------------------------------

// holdMemberRow takes the row lock member removal takes, in its own transaction,
// and returns a release function.
func holdMemberRow(t *testing.T, userID uuid.UUID) func() {
	t.Helper()
	holder := database.DB.Begin()
	if holder.Error != nil {
		t.Fatal(holder.Error)
	}
	if err := holder.Exec("SELECT id FROM users WHERE id = ? FOR NO KEY UPDATE", userID).Error; err != nil {
		holder.Rollback()
		t.Fatal(err)
	}
	released := false
	return func() {
		if !released {
			released = true
			holder.Rollback()
		}
	}
}

// waitsForMemberLock runs reverse while a member's row is held as removal holds
// it, and checks that reverse waits for the lock rather than posting past it.
func waitsForMemberLock(t *testing.T, userID uuid.UUID, reverse func() error) {
	t.Helper()
	release := holdMemberRow(t, userID)
	defer release()
	done := make(chan error, 1)
	go func() { done <- reverse() }()
	select {
	case err := <-done:
		t.Fatalf("reversal finished while a removal held the member (err %v): members are not SHARE-locked", err)
	case <-time.After(400 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reversal did not finish after the member lock was released")
	}
}

func TestReversalsShareLockTheirMembers(t *testing.T) {
	t.Run("shared expense through the corrector", func(t *testing.T) {
		f := newExpenseAmendFixture(t)
		payer, a := f.members[0], f.members[1]
		original := f.confirm(t, equalExpense(&payer.ID, 1000, payer, a))
		waitsForMemberLock(t, a.ID, func() error {
			_, err := f.corrector.Reverse(original.ID, "Never happened", uuid.New(), &f.admin)
			return err
		})
		assertBalanced(t)
	})
	t.Run("settlement through the corrector", func(t *testing.T) {
		f := newAmendFixture(t)
		waitsForMemberLock(t, f.players[2].ID, func() error {
			_, err := f.corrector.Reverse(f.original.TransactionID, "Session did not happen", uuid.New(), &f.admin)
			return err
		})
		assertBalanced(t)
	})
	t.Run("settlement reversal route", func(t *testing.T) {
		f := newAmendFixture(t)
		waitsForMemberLock(t, f.players[2].ID, func() error {
			_, err := f.settlement.ReverseSettlement(f.original.ID, "Session did not happen", f.admin.ID)
			return err
		})
		assertBalanced(t)
	})
}

func TestSharedExpenseAmendIgnoresUnrelatedAssetChanges(t *testing.T) {
	f := newExpenseAmendFixture(t)
	payer, a, other := f.members[0], f.members[1], f.members[2]
	original := f.confirm(t, equalExpense(&payer.ID, 2000, payer, a))
	in := f.seed(t, original.ID)
	in.TotalCents = 2400
	preview, err := f.corrector.Preview(original.ID, AmendRequest{Expense: &in}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	// Stock and bank move for reasons that have nothing to do with the expense.
	if _, err := f.ledger.RecordShuttlePurchase(AssetPurchaseInput{AmountCents: 6000, Units: 12, Description: "tube", CreatedBy: f.admin.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ledger.RecordTopup(CashInput{UserID: other.ID, AmountCents: 5000, CreatedBy: f.admin.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.corrector.Amend(original.ID, AmendRequest{Expense: &in, Reason: "Tip", RequestID: uuid.New(), ExpectedFingerprint: preview.Fingerprint}, &f.admin); err != nil {
		t.Fatalf("an unrelated shuttle purchase or top-up made the expense preview stale: %v", err)
	}
	assertBalanced(t)
}

// asAmendForm turns a seed into what the amend form sends: per_hour true and
// every line as an hour list, with in_base and in_extra derived from it.
func asAmendForm(in SettlementAmendInput) SettlementAmendInput {
	baseSlots, extraSlots := slotCounts(in.BaseHours, in.ExtraHours)
	out := in
	out.PerHour = true
	out.Lines = make([]LineInput, len(in.Lines))
	for i, line := range in.Lines {
		hours := lineSlots(line, baseSlots, extraSlots)
		form := LineInput{UserID: line.UserID, GuestName: line.GuestName, HoursPlayed: hours, Comped: line.Comped}
		for _, h := range hours {
			form.InBase = form.InBase || h <= baseSlots
			form.InExtra = form.InExtra || h > baseSlots
		}
		out.Lines[i] = form
	}
	return out
}

func TestAmendBandSettlementKeepsTheBandRules(t *testing.T) {
	f := newAmendFixture(t) // a band settlement: lines carry in_base and in_extra only
	if len(f.original.HourBands) != 0 {
		t.Fatal("fixture should be a band settlement")
	}
	seed := f.seed(t, f.original.TransactionID)
	if seed.PerHour {
		t.Fatal("a band settlement must seed as band")
	}
	form := asAmendForm(seed)

	// The untouched form is no change, although it arrives as per-hour lines.
	_, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &form}, &f.admin)
	wantLedgerCode(t, err, CodeNoChange)

	// Only the extra rate changes. The per-hour form and the band form must cost
	// identically, by the band rules, so spare cents land where they did.
	form.ExtraRateCents = ptrInt64(2900)
	band := seed
	band.ExtraRateCents = ptrInt64(2900)
	fromForm, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &form}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	fromBand, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &band}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromForm.SettlementPreview.HourBands) != 0 {
		t.Fatalf("band layout was costed by the hour: %+v", fromForm.SettlementPreview.HourBands)
	}
	if !sameJSON(fromForm.Changes, fromBand.Changes) || fromForm.NewTotalCents != fromBand.NewTotalCents || fromForm.Fingerprint != fromBand.Fingerprint {
		t.Fatalf("per-hour form %+v differs from band rules %+v", fromForm.Changes, fromBand.Changes)
	}
	// Mia played standard hours only, so her charge, remainder cent included, is
	// exactly what it was.
	for _, ch := range fromForm.Changes {
		if ch.UserID == f.players[2].ID && ch.changed() {
			t.Fatalf("an extra-rate fix moved a standard-hours player's cent: %+v", ch)
		}
	}
	result, err := f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &form, Reason: "Extra court was $29", RequestID: uuid.New(), ExpectedFingerprint: fromForm.Fingerprint}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if f.notifier.countFor(f.players[2].ID) != 0 {
		t.Fatal("an unchanged member was notified")
	}
	live := liveSettlement(t, f.session.ID)
	if live.TransactionID != result.Replacement.ID || len(live.HourBands) != 0 {
		t.Fatalf("replacement is not a band settlement: %+v", live)
	}
	for _, line := range live.Lines {
		if line.HoursPlayed != nil {
			t.Fatalf("band replacement stored hours: %+v", line)
		}
	}
	assertBalanced(t)

	// A layout no band can express is costed by the hour.
	next := asAmendForm(f.seed(t, result.Replacement.ID))
	for i := range next.Lines {
		if next.Lines[i].UserID == f.players[2].ID {
			next.Lines[i].HoursPlayed = []int{2}
		}
	}
	perHour, err := f.corrector.Preview(result.Replacement.ID, AmendRequest{Settlement: &next}, &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(perHour.SettlementPreview.HourBands) == 0 {
		t.Fatal("a partial-hour layout was not costed by the hour")
	}
}

func TestLegacyReversalKeepsItsOwnLedgerRow(t *testing.T) {
	f := newAmendFixture(t)
	player := f.players[2]
	originalTxn := loadTxn(t, f.original.TransactionID)
	reversal, err := f.settlement.ReverseSettlement(f.original.ID, "Session did not happen", f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	find := func() (*LedgerActivityView, *LedgerActivityView) {
		t.Helper()
		activity, _, err := f.ledger.Activity(LedgerHistoryFilter{UserID: &player.ID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		var game, entry *LedgerActivityView
		for i := range activity {
			a := &activity[i]
			if a.Game != nil && a.Game.SessionID == f.session.ID {
				game = a
			}
			if a.Entry != nil && a.Entry.TransactionID == reversal.ID {
				entry = a
			}
		}
		return game, entry
	}

	// A reversal dated at the original folds into the game row, at its date.
	game, entry := find()
	if game == nil || !game.Game.Reversed || entry != nil || !game.OccurredAt.Equal(originalTxn.OccurredAt) {
		t.Fatalf("018 reversal: game %+v, separate row %+v", game, entry)
	}

	// Before 018 a reversal was dated when it was recorded.
	later := originalTxn.OccurredAt.AddDate(0, 0, 10)
	if err := database.DB.Exec("UPDATE transactions SET occurred_at = ? WHERE id = ?", later, reversal.ID).Error; err != nil {
		t.Fatal(err)
	}
	game, entry = find()
	if game == nil || !game.Game.Reversed || !game.OccurredAt.Equal(originalTxn.OccurredAt) {
		t.Fatalf("legacy reversed game moved off its played date: %+v", game)
	}
	if entry == nil || !entry.OccurredAt.Equal(later) {
		t.Fatalf("legacy reversal lost its own row: %+v", entry)
	}
	// Running balances: the game row shows the charge, the reversal row clears it.
	var recorded models.Settlement
	if err := database.DB.Preload("Lines").First(&recorded, "id = ?", f.original.ID).Error; err != nil {
		t.Fatal(err)
	}
	var charge int64
	for _, line := range recorded.Lines {
		if line.UserID == player.ID {
			charge += line.AmountCents
		}
	}
	if charge == 0 {
		t.Fatal("fixture player has no charge")
	}
	for _, share := range game.Game.Shares {
		if share.UserID != nil && *share.UserID == player.ID && share.BalanceAfterCents != -charge {
			t.Fatalf("game balance after = %d, want %d", share.BalanceAfterCents, -charge)
		}
	}
	if entry.Entry.BalanceAfterCents != 0 {
		t.Fatalf("reversal row balance after = %d, want 0", entry.Entry.BalanceAfterCents)
	}
}

func TestAmendRefusesToChangeARemovedMembersAmount(t *testing.T) {
	f := newAmendFixture(t)
	mia := f.players[2] // standard hours only
	removeMember(t, mia)

	// Dropping her would leave a removed account with a balance.
	in := f.seed(t, f.original.TransactionID)
	var kept []LineInput
	for _, line := range in.Lines {
		if line.UserID != mia.ID {
			kept = append(kept, line)
		}
	}
	in.Lines = kept
	_, err := f.corrector.Preview(f.original.TransactionID, AmendRequest{Settlement: &in}, &f.admin)
	wantLedgerCode(t, err, CodeRemovedMemberChanged)
	var ledgerErr *LedgerError
	if !errors.As(err, &ledgerErr) || ledgerErr.Status != 422 || ledgerErr.Message != mia.DisplayName()+" has been removed. Reinstate them before changing their amount." {
		t.Fatalf("error = %+v", err)
	}

	// A rate she paid changes her amount too.
	in = f.seed(t, f.original.TransactionID)
	in.BaseRateCents = ptrInt64(2400)
	_, err = f.corrector.Amend(f.original.TransactionID, AmendRequest{Settlement: &in, Reason: "rate", RequestID: uuid.New(), ExpectedFingerprint: strings.Repeat("a", 64)}, &f.admin)
	wantLedgerCode(t, err, CodeRemovedMemberChanged)

	// A change that leaves her amount alone is accepted.
	in = f.seed(t, f.original.TransactionID)
	in.ExtraRateCents = ptrInt64(2900)
	f.amend(t, f.original.TransactionID, in, "Extra court was $29")
	assertBalanced(t)
}

func TestCorrectionReasonLineBreaks(t *testing.T) {
	f := newExpenseAmendFixture(t)
	payer, a := f.members[0], f.members[1]
	original := f.confirm(t, equalExpense(&payer.ID, 1000, payer, a))

	_, err := f.corrector.Reverse(original.ID, "Typed on\rWindows", uuid.New(), &f.admin)
	wantLedgerCode(t, err, CodeReasonRequired)
	_, err = f.corrector.Reverse(original.ID, "Bell\a", uuid.New(), &f.admin)
	wantLedgerCode(t, err, CodeReasonRequired)

	reversal, err := f.corrector.Reverse(original.ID, "Line one\r\nLine two\r\n", uuid.New(), &f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if stored := loadTxn(t, reversal.ID).CorrectionReason; stored != "Line one\nLine two" {
		t.Fatalf("stored reason %q, want CRLF stored as LF", stored)
	}
}

func TestConcurrentTopupAmendAndReversePostOneInverse(t *testing.T) {
	requireDB(t)
	admin, member := newUser(t, "admin"), newUser(t, "member")
	promoteAdmin(t, &admin)
	ledger := NewLedgerService()
	original, err := ledger.RecordTopup(CashInput{UserID: member.ID, AmountCents: 5000, CreatedBy: admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	corrector := NewTransactionCorrector(ledger)
	seed, err := corrector.Seed(original.ID)
	if err != nil {
		t.Fatal(err)
	}
	input := seed.Topup.Input
	input.AmountCents = 4000
	change := AmendRequest{Topup: &input, RequestID: uuid.New(), Reason: "Incorrect amount"}
	amendPreview, err := corrector.Preview(original.ID, change, &admin)
	if err != nil {
		t.Fatal(err)
	}
	change.ExpectedFingerprint = amendPreview.Fingerprint
	reversalPreview, err := corrector.Preview(original.ID, AmendRequest{TopupReversal: true}, &admin)
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := corrector.Amend(original.ID, change, &admin)
		results <- err
	}()
	go func() {
		<-start
		_, err := corrector.Reverse(original.ID, "Duplicate", uuid.New(), &admin, reversalPreview.Fingerprint)
		results <- err
	}()
	close(start)
	first, second := <-results, <-results
	if first != nil && second != nil || first == nil && second == nil {
		t.Fatalf("expected one successful write: %v / %v", first, second)
	}
	if first != nil {
		wantLedgerCode(t, first, CodeNotCurrent)
	} else {
		wantLedgerCode(t, second, CodeNotCurrent)
	}
	var reversals int64
	if err := database.DB.Model(&models.Transaction{}).Where("reverses_transaction_id = ?", original.ID).Count(&reversals).Error; err != nil || reversals != 1 {
		t.Fatalf("expected one persisted inverse, got %d (%v)", reversals, err)
	}
	position, err := ledger.Position()
	if err != nil || position.Assets.BankCents != position.Liabilities.PlayerBalancesCents {
		t.Fatalf("ledger does not reconcile: %+v (%v)", position, err)
	}
}

func (f SharedExpenseFields) input() SharedExpenseInput {
	return SharedExpenseInput{Description: f.Description, OccurredOn: f.OccurredOn, TotalCents: f.TotalCents,
		PayerUserID: f.PayerUserID, SplitMethod: f.SplitMethod, Participants: f.Participants}
}
