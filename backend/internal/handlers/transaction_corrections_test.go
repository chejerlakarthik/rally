package handlers

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
	"github.com/weekday-masters/backend/internal/utils"
)

// Spec 018 routes: GET/POST /api/admin/transactions/:id/amend[/preview] and
// POST /api/admin/transactions/:id/reverse.

func settleForAmend(t *testing.T, h *harness, admin *models.User, players ...*models.User) (*models.Session, models.Settlement) {
	t.Helper()
	session := pastSession(t, h, admin)
	lines := []map[string]any{}
	for _, p := range players {
		lines = append(lines, map[string]any{"user_id": p.ID.String(), "in_base": true, "in_extra": true})
	}
	var created struct {
		Settlement models.Settlement `json:"settlement"`
	}
	h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID), map[string]any{
		"lines": lines, "actual_shuttles": 3, "base_hours": 2, "base_rate_cents": 2500,
		"extra_hours": 1, "extra_rate_cents": 3000, "shuttles_per_hour": 1.5,
	}).expect(http.StatusCreated).decode(&created)
	return session, created.Settlement
}

func TestAmendRoutesRequireApprovedAdmin(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	_, settlement := settleForAmend(t, h, admin, player)
	base := fmt.Sprintf("/api/admin/transactions/%s", settlement.TransactionID)
	body := map[string]any{"settlement": map[string]any{"extra_rate_cents": 2900}, "reason": "r", "request_id": uuid.NewString()}
	for _, actor := range []struct {
		user *models.User
		want int
	}{
		{nil, http.StatusUnauthorized},
		{player, http.StatusForbidden},
		{makeUser(t, models.RoleAdmin, models.MembershipPending), http.StatusForbidden},
		{makeUser(t, models.RoleAdmin, models.MembershipRemoved), http.StatusForbidden},
	} {
		h.as(actor.user).get(base + "/amend").expect(actor.want)
		h.as(actor.user).post(base+"/amend/preview", body).expect(actor.want)
		h.as(actor.user).post(base+"/amend", body).expect(actor.want)
		h.as(actor.user).post(base+"/reverse", body).expect(actor.want)
	}
	var reversals int64
	if err := database.DB.Model(&models.Transaction{}).Where("reverses_transaction_id = ?", settlement.TransactionID).Count(&reversals).Error; err != nil || reversals != 0 {
		t.Fatalf("unauthorized request wrote money: %d %v", reversals, err)
	}
}

func TestAmendSettlementOverHTTP(t *testing.T) {
	h := newHarness(t)
	admin, a, b := makeAdmin(t), makePlayer(t), makePlayer(t)
	session, settlement := settleForAmend(t, h, admin, a, b)
	base := fmt.Sprintf("/api/admin/transactions/%s", settlement.TransactionID)

	var seed struct {
		Kind          string    `json:"kind"`
		TransactionID uuid.UUID `json:"transaction_id"`
		Actionable    bool      `json:"actionable"`
		Settlement    struct {
			SessionID    uuid.UUID      `json:"session_id"`
			SessionTitle string         `json:"session_title"`
			SettlementID uuid.UUID      `json:"settlement_id"`
			Input        map[string]any `json:"input"`
		} `json:"settlement"`
	}
	h.as(admin).get(base + "/amend").expect(http.StatusOK).decode(&seed)
	if seed.Kind != "session_settlement" || !seed.Actionable || seed.Settlement.SessionID != session.ID || seed.Settlement.SettlementID != settlement.ID ||
		seed.Settlement.Input["extra_rate_cents"] != float64(3000) || seed.Settlement.Input["actual_shuttles"] != float64(3) {
		t.Fatalf("seed: %+v", seed)
	}

	input := seed.Settlement.Input
	// No change is refused.
	body := h.as(admin).post(base+"/amend/preview", map[string]any{"settlement": input}).expect(http.StatusUnprocessableEntity).ledgerError()
	if body.Code != "no_change" {
		t.Fatalf("code %s", body.Code)
	}
	input["extra_rate_cents"] = 2900
	var preview services.AmendPreview
	h.as(admin).post(base+"/amend/preview", map[string]any{"settlement": input}).expect(http.StatusOK).decode(&preview)
	if preview.OldTotalCents-preview.NewTotalCents != 100 || len(preview.Changes) != 2 || preview.SettlementPreview == nil || len(preview.Fingerprint) != 64 {
		t.Fatalf("preview: %+v", preview)
	}

	request := map[string]any{"settlement": input, "request_id": uuid.NewString(), "expected_fingerprint": preview.Fingerprint}
	body = h.as(admin).post(base+"/amend", request).expect(http.StatusBadRequest).ledgerError()
	if body.Code != "reason_required" {
		t.Fatalf("code %s", body.Code)
	}
	request["reason"] = "Venue charged $29/h for the extra court."
	stale := map[string]any{"settlement": input, "request_id": uuid.NewString(), "expected_fingerprint": fmt.Sprintf("%064d", 0), "reason": "x"}
	body = h.as(admin).post(base+"/amend", stale).expect(http.StatusConflict).ledgerError()
	if body.Code != "stale_preview" {
		t.Fatalf("code %s", body.Code)
	}

	var result struct {
		Replacement models.Transaction `json:"replacement"`
		Reversal    models.Transaction `json:"reversal"`
	}
	h.as(admin).post(base+"/amend", request).expect(http.StatusCreated).decode(&result)
	if result.Replacement.CorrectsTransactionID == nil || *result.Replacement.CorrectsTransactionID != settlement.TransactionID ||
		result.Reversal.ReversesTransactionID == nil || *result.Reversal.ReversesTransactionID != settlement.TransactionID {
		t.Fatalf("result: %+v", result)
	}
	// An identical retry returns the first result.
	var retried struct {
		Replacement models.Transaction `json:"replacement"`
	}
	h.as(admin).post(base+"/amend", request).expect(http.StatusCreated).decode(&retried)
	if retried.Replacement.ID != result.Replacement.ID {
		t.Fatal("retry posted again")
	}
	// The original is no longer current.
	body = h.as(admin).post(base+"/amend/preview", map[string]any{"settlement": input}).expect(http.StatusConflict).ledgerError()
	if body.Code != "not_current" {
		t.Fatalf("code %s", body.Code)
	}
	h.as(admin).get(base + "/amend").expect(http.StatusOK).decode(&seed)
	if seed.Actionable {
		t.Fatal("an amended original is still actionable")
	}

	// Members see the live version and the history.
	var view services.SettlementView
	h.as(a).get(fmt.Sprintf("/api/sessions/%s/settlement", session.ID)).expect(http.StatusOK).decode(&view)
	if !view.Amended || view.TransactionID == nil || *view.TransactionID != result.Replacement.ID || len(view.History) != 1 {
		t.Fatalf("settlement view: %+v", view)
	}
	var activity struct {
		Items []services.LedgerActivityView `json:"items"`
	}
	h.as(a).get("/api/accounts/activity?scope=mine").expect(http.StatusOK).decode(&activity)
	games := 0
	for _, item := range activity.Items {
		if item.Entry != nil && item.Entry.Kind == models.TxnReversal {
			t.Fatal("chained reversal listed as its own row")
		}
		if item.Game != nil {
			games++
			if !item.Game.Amended || item.Game.TransactionID == nil || *item.Game.TransactionID != result.Replacement.ID ||
				item.Game.Reason != "Venue charged $29/h for the extra court." || len(item.Game.History) != 1 {
				t.Fatalf("game: %+v", item.Game)
			}
		}
	}
	if games != 1 {
		t.Fatalf("games = %d, want one row for the chain", games)
	}

	// Reverse the replacement: the session is awaiting settlement again.
	reverse := fmt.Sprintf("/api/admin/transactions/%s/reverse", result.Replacement.ID)
	body = h.as(admin).post(reverse, map[string]any{"request_id": uuid.NewString()}).expect(http.StatusBadRequest).ledgerError()
	if body.Code != "reason_required" {
		t.Fatalf("code %s", body.Code)
	}
	var reversal models.Transaction
	h.as(admin).post(reverse, map[string]any{"reason": "Session cancelled late", "request_id": uuid.NewString()}).expect(http.StatusCreated).decode(&reversal)
	if reversal.CorrectionReason != "Session cancelled late" {
		t.Fatalf("reversal %+v", reversal)
	}
	h.as(a).get(fmt.Sprintf("/api/sessions/%s/settlement", session.ID)).expect(http.StatusNotFound)
}

func TestAmendAndReverseSharedExpenseOverHTTP(t *testing.T) {
	h := newHarness(t)
	mountSharedExpenses(h)
	admin, a, b := makeAdmin(t), makePlayer(t), makePlayer(t)
	body := sharedExpenseBody(a, a, b)
	var preview services.SharedExpensePreview
	h.as(admin).post("/api/admin/expenses/preview", body).expect(200).decode(&preview)
	body["expected_preview"], body["request_id"] = preview.Fingerprint, uuid.New()
	var txn models.Transaction
	h.as(admin).post("/api/admin/expenses", body).expect(201).decode(&txn)

	base := fmt.Sprintf("/api/admin/transactions/%s", txn.ID)
	var seed services.AmendSeed
	h.as(admin).get(base + "/amend").expect(http.StatusOK).decode(&seed)
	if seed.Expense == nil || seed.Expense.FromLedger || seed.Expense.Input.TotalCents != 9000 {
		t.Fatalf("seed: %+v", seed)
	}
	expense := seed.Expense.Input
	expense.TotalCents = 9600
	var amendPreview services.AmendPreview
	h.as(admin).post(base+"/amend/preview", map[string]any{"expense": expense}).expect(http.StatusOK).decode(&amendPreview)
	if amendPreview.ExpensePreview == nil || amendPreview.NewTotalCents != 9600 {
		t.Fatalf("preview: %+v", amendPreview)
	}
	var result services.AmendResult
	h.as(admin).post(base+"/amend", map[string]any{"expense": expense, "reason": "Tip", "request_id": uuid.NewString(), "expected_fingerprint": amendPreview.Fingerprint}).
		expect(http.StatusCreated).decode(&result)

	// The shared-expense filter preserves the full group and excludes top-ups.
	topup(t, h, admin, a, 2000)
	var activity struct {
		Items []services.LedgerActivityView `json:"items"`
	}
	h.as(b).get("/api/accounts/activity?scope=all&type=shared_expense&limit=1").expect(http.StatusOK).decode(&activity)
	if len(activity.Items) != 1 {
		t.Fatalf("items: %+v", activity.Items)
	}
	var row *services.LedgerExpenseView
	for _, item := range activity.Items {
		if item.Expense != nil {
			row = item.Expense
		}
	}
	if row == nil || !row.Amended || !row.SharesAvailable || row.TotalCents != 9600 || len(row.Shares) != 2 || row.Payer.Name == "" {
		t.Fatalf("expense row: %+v", row)
	}

	reverse := fmt.Sprintf("/api/admin/transactions/%s/reverse", result.Replacement.ID)
	h.as(admin).post(reverse, map[string]any{"reason": "Duplicate", "request_id": uuid.NewString()}).expect(http.StatusCreated)
	errBody := h.as(admin).post(base+"/reverse", map[string]any{"reason": "Duplicate", "request_id": uuid.NewString()}).expect(http.StatusConflict).ledgerError()
	if errBody.Code != "not_current" {
		t.Fatalf("code %s", errBody.Code)
	}
}

func TestAmendRoutesRefuseOtherKinds(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	var txn models.Transaction
	h.as(admin).post("/api/admin/transactions/withdrawal", map[string]any{"request_id": uuid.NewString(), "user_id": player.ID, "amount_cents": 5000}).expect(http.StatusCreated).decode(&txn)
	id := txn.ID
	body := h.as(admin).get(fmt.Sprintf("/api/admin/transactions/%s/amend", id)).expect(http.StatusUnprocessableEntity).ledgerError()
	if body.Code != "not_correctable" {
		t.Fatalf("code %s", body.Code)
	}
	h.as(admin).get("/api/admin/transactions/not-a-uuid/amend").expect(http.StatusBadRequest)
	h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/amend/preview", uuid.New()), map[string]any{}).expect(http.StatusNotFound)
	h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/amend", id), "not an object").expect(http.StatusBadRequest)
}

func TestReviewedTopupAmendAndReverseOverHTTP(t *testing.T) {
	h := newHarness(t)
	admin, originalMember, recipient := makeAdmin(t), makePlayer(t), makePlayer(t)
	id := topup(t, h, admin, originalMember, 5000)
	base := "/api/admin/transactions/" + id
	var seed services.AmendSeed
	h.as(admin).get(base + "/amend").expect(http.StatusOK).decode(&seed)
	if seed.Topup == nil || seed.Topup.Input.AmountCents != 5000 || seed.Topup.Input.UserID != originalMember.ID {
		t.Fatalf("bad top-up seed: %+v", seed)
	}
	input := seed.Topup.Input
	input.UserID, input.AmountCents, input.OccurredOn, input.Description = recipient.ID, 4000, "2024-04-02", "Corrected bank transfer"
	body := map[string]any{"topup": input, "reason": "Wrong recipient and amount", "request_id": uuid.New()}
	var preview services.AmendPreview
	h.as(originalMember).post(base+"/amend/preview", body).expect(http.StatusForbidden)
	h.as(admin).post(base+"/amend/preview", body).expect(http.StatusOK).decode(&preview)
	if preview.Assets.Before.BankCents != 5000 || preview.Assets.After.BankCents != 4000 || len(preview.TopupBalances) != 2 {
		t.Fatalf("bad top-up review: %+v", preview)
	}

	// A separate payment changes the bank after review.
	topup(t, h, admin, originalMember, 1000)
	body["expected_fingerprint"] = preview.Fingerprint
	stale := h.as(admin).post(base+"/amend", body).expect(http.StatusConflict).ledgerError()
	if stale.Code != "stale_preview" {
		t.Fatalf("expected a fresh review, got %s", stale.Code)
	}
	h.as(admin).post(base+"/amend/preview", body).expect(http.StatusOK).decode(&preview)
	body["expected_fingerprint"] = preview.Fingerprint
	var result, replay services.AmendResult
	h.as(admin).post(base+"/amend", body).expect(http.StatusCreated).decode(&result)
	h.as(admin).post(base+"/amend", body).expect(http.StatusCreated).decode(&replay)
	if result.Replacement.ID != replay.Replacement.ID || result.Reversal.ID != replay.Reversal.ID ||
		result.Replacement.Description != input.Description ||
		result.Replacement.OccurredAt.In(utils.SydneyLocation).Format("2006-01-02") != input.OccurredOn {
		t.Fatalf("bad result/replay: %+v / %+v", result, replay)
	}

	var activity struct {
		Items []services.LedgerActivityView `json:"items"`
		Total int                           `json:"total"`
	}
	h.as(originalMember).get("/api/accounts/activity?type=topup&limit=1&offset=1").expect(http.StatusOK).decode(&activity)
	if activity.Total != 2 || len(activity.Items) != 1 || activity.Items[0].Entry.TransactionID != result.Replacement.ID ||
		activity.Items[0].Entry.AmountCents != 0 || len(activity.Items[0].TopupHistory) != 1 {
		t.Fatalf("former member's filtered ledger: %+v", activity)
	}

	current := "/api/admin/transactions/" + result.Replacement.ID.String()
	reversal := map[string]any{"reason": "Transfer duplicated", "request_id": uuid.New()}
	h.as(admin).post(current+"/reverse", reversal).expect(http.StatusConflict)
	h.as(admin).post(current+"/amend/preview", map[string]any{"topup_reversal": true}).expect(http.StatusOK).decode(&preview)
	reversal["expected_fingerprint"] = preview.Fingerprint
	var inverse models.Transaction
	h.as(admin).post(current+"/reverse", reversal).expect(http.StatusCreated).decode(&inverse)
	if inverse.ReversesTransactionID == nil || *inverse.ReversesTransactionID != result.Replacement.ID {
		t.Fatalf("incorrect inverse: %+v", inverse)
	}
	var raw struct {
		Items []services.LedgerEntryView `json:"items"`
	}
	h.as(recipient).get("/api/accounts/entries?type=topup").expect(http.StatusOK).decode(&raw)
	if len(raw.Items) != 2 || raw.Items[0].Kind != models.TxnReversal || raw.Items[0].BalanceAfterCents != 0 {
		t.Fatalf("raw filtered ledger: %+v", raw)
	}
}
