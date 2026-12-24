package handlers

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
)

// The services own the arithmetic and have their own tests. What these assert is
// the HTTP surface: status codes, error shapes, and the structured codes the
// frontend keys off — the settlement form cannot tell "you are short on
// shuttles" from "the server fell over" unless this layer says so.

// errorBody is the structured failure shape from contracts/README.md.
type errorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

func (r *response) ledgerError() errorBody {
	r.t.Helper()
	var body errorBody
	r.decode(&body)
	return body
}

func topup(t *testing.T, h *harness, admin, user *models.User, cents int64) string {
	t.Helper()
	var txn struct {
		ID string `json:"id"`
	}
	h.as(admin).post("/api/admin/transactions/topup", map[string]any{
		"request_id":   uuid.NewString(),
		"user_id":      user.ID.String(),
		"amount_cents": cents,
		"description":  "Bank transfer",
	}).expect(http.StatusCreated).decode(&txn)
	return txn.ID
}

func TestListBalancesReturnsEveryMember(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	topup(t, h, admin, player, 5000)

	var body struct {
		Items []struct {
			UserID       string `json:"user_id"`
			Name         string `json:"name"`
			BalanceCents int64  `json:"balance_cents"`
		} `json:"items"`
	}
	h.as(player).get("/api/accounts").expect(http.StatusOK).decode(&body)

	if len(body.Items) != 2 {
		t.Fatalf("got %d balances, want 2", len(body.Items))
	}

	byUser := map[string]int64{}
	for _, item := range body.Items {
		byUser[item.UserID] = item.BalanceCents
	}
	if byUser[player.ID.String()] != 5000 {
		t.Errorf("player balance = %d, want 5000", byUser[player.ID.String()])
	}
}

// The header chip asks for this on nearly every screen, so it returns the state
// as well as the number — the threshold rule lives on the server so there is one
// definition of "running low" rather than two.
func TestGetMyBalanceReportsState(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	var body struct {
		BalanceCents int64  `json:"balance_cents"`
		State        string `json:"state"`
	}

	player := makePlayer(t)
	h.as(player).get("/api/accounts/me").expect(http.StatusOK).decode(&body)
	if body.State != "low" {
		t.Errorf("a member at zero reads %q, want low", body.State)
	}

	topup(t, h, admin, player, 5000)
	h.as(player).get("/api/accounts/me").expect(http.StatusOK).decode(&body)
	if body.BalanceCents != 5000 || body.State != "ok" {
		t.Errorf("got %d / %q, want 5000 / ok", body.BalanceCents, body.State)
	}
}

func TestGetMyEntriesReturnsARunningBalance(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	topup(t, h, admin, player, 5000)
	topup(t, h, admin, player, 2500)

	var body struct {
		Items []struct {
			Kind              string `json:"kind"`
			AmountCents       int64  `json:"amount_cents"`
			BalanceAfterCents int64  `json:"balance_after_cents"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	h.as(player).get("/api/accounts/me/entries").expect(http.StatusOK).decode(&body)

	if body.Total != 2 {
		t.Fatalf("total = %d, want 2", body.Total)
	}
	if body.Items[0].BalanceAfterCents != 7500 {
		t.Errorf("newest running balance = %d, want 7500", body.Items[0].BalanceAfterCents)
	}
}

func TestRecordTopupRejectsBadInput(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	h.as(admin).post("/api/admin/transactions/topup", map[string]any{
		"request_id":   uuid.NewString(),
		"user_id":      "not-a-uuid",
		"amount_cents": 5000,
	}).expect(http.StatusBadRequest)

	h.as(admin).post("/api/admin/transactions/topup", map[string]any{
		"request_id":   uuid.NewString(),
		"user_id":      player.ID.String(),
		"amount_cents": 5000,
		"occurred_at":  "last Tuesday",
	}).expect(http.StatusBadRequest)
}

// Spec 018: the generic reversal route has handlers only for session
// settlements and shared expenses. A top-up keeps its own rules, so the route
// refuses it with a code the frontend can act on, and writes nothing.
func TestReverseTransactionRefusesKindsWithoutAHandler(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	var withdrawal models.Transaction
	h.as(admin).post("/api/admin/transactions/withdrawal", map[string]any{"request_id": uuid.NewString(), "user_id": player.ID, "amount_cents": 5000}).expect(http.StatusCreated).decode(&withdrawal)
	id := withdrawal.ID
	path := fmt.Sprintf("/api/admin/transactions/%s/reverse", id)

	body := h.as(admin).post(path, map[string]any{"reason": "wrong player", "request_id": uuid.NewString()}).
		expect(http.StatusUnprocessableEntity).ledgerError()
	if body.Code != "not_correctable" {
		t.Errorf("code = %q, want not_correctable", body.Code)
	}
	var reversals int64
	if err := database.DB.Model(&models.Transaction{}).Where("reverses_transaction_id = ?", id).Count(&reversals).Error; err != nil || reversals != 0 {
		t.Fatalf("refused reversal wrote %d reversals: %v", reversals, err)
	}
}

func TestReverseTransactionRejectsAnUnknownID(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/reverse", uuid.New()), nil).
		expect(http.StatusBadRequest)
	body := h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/reverse", uuid.New()),
		map[string]any{"reason": "typo", "request_id": uuid.NewString()}).expect(http.StatusNotFound).ledgerError()
	if body.Code != "not_found" {
		t.Errorf("code = %q, want not_found", body.Code)
	}
	h.as(admin).post("/api/admin/transactions/not-a-uuid/reverse", nil).
		expect(http.StatusBadRequest)
}

func TestOpeningBalancesAcceptedOnce(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	payload := map[string]any{
		"players": []map[string]any{
			{"user_id": player.ID.String(), "balance_cents": 4250},
		},
		"bank_cents":         4250,
		"court_credit_cents": 0,
		"shuttle_stock":      map[string]any{"units": 0, "amount_cents": 0},
	}

	h.as(admin).post("/api/admin/transactions/opening-balances", payload).expect(http.StatusCreated)

	body := h.as(admin).post("/api/admin/transactions/opening-balances", payload).
		expect(http.StatusConflict).ledgerError()
	if body.Code != "opening_balances_already_recorded" {
		t.Errorf("code = %q, want opening_balances_already_recorded", body.Code)
	}
}

func TestAssetPurchasesMoveNoPlayerBalance(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	topup(t, h, admin, player, 20000)

	h.as(admin).post("/api/admin/transactions/court-credit", map[string]any{
		"request_id": uuid.NewString(), "amount_cents": 10000, "description": "venue top-up",
	}).expect(http.StatusCreated)

	h.as(admin).post("/api/admin/transactions/shuttle-purchase", map[string]any{
		"request_id": uuid.NewString(), "units": 12, "amount_cents": 5000, "description": "1 tube",
	}).expect(http.StatusCreated)

	var position struct {
		Assets struct {
			BankCents         int64 `json:"bank_cents"`
			CourtCreditCents  int64 `json:"court_credit_cents"`
			ShuttleStockCents int64 `json:"shuttle_stock_cents"`
			ShuttleStockUnits int   `json:"shuttle_stock_units"`
			TotalCents        int64 `json:"total_cents"`
		} `json:"assets"`
		Liabilities struct {
			PlayerBalancesCents int64 `json:"player_balances_cents"`
		} `json:"liabilities"`
		Balanced bool `json:"balanced"`
	}
	h.as(admin).get("/api/admin/position").expect(http.StatusOK).decode(&position)

	if position.Assets.TotalCents != 20000 {
		t.Errorf("total assets = %d, want 20000 — buying things does not change what the club holds",
			position.Assets.TotalCents)
	}
	if position.Liabilities.PlayerBalancesCents != 20000 {
		t.Errorf("player balances = %d, want 20000", position.Liabilities.PlayerBalancesCents)
	}
	if position.Assets.ShuttleStockUnits != 12 {
		t.Errorf("stock units = %d, want 12", position.Assets.ShuttleStockUnits)
	}
	if !position.Balanced {
		t.Error("position reports unbalanced")
	}
}

func TestIntegrityReportsBalanced(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	topup(t, h, admin, player, 5000)

	var report struct {
		Balanced      bool  `json:"balanced"`
		ResidualCents int64 `json:"residual_cents"`
		Entries       int64 `json:"entries_checked"`
	}
	h.as(admin).get("/api/admin/position/integrity").expect(http.StatusOK).decode(&report)

	if !report.Balanced || report.ResidualCents != 0 {
		t.Errorf("integrity: balanced=%v residual=%d", report.Balanced, report.ResidualCents)
	}
	if report.Entries == 0 {
		t.Error("integrity checked zero entries")
	}
}

func TestSharedMoneyRoutesEnforceAccessAndFilters(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	pending := makePending(t)
	removed := makeUser(t, models.RolePlayer, models.MembershipRemoved)
	topup(t, h, admin, admin, 1000)
	topup(t, h, admin, player, 5000)
	for _, path := range []string{"/api/position", "/api/accounts/entries?scope=all", "/api/accounts/activity?scope=all", "/api/accounts/me/spend"} {
		h.as(nil).get(path).expect(http.StatusUnauthorized)
		h.as(pending).get(path).expect(http.StatusForbidden)
		h.as(removed).get(path).expect(http.StatusForbidden)
		h.as(player).get(path).expect(http.StatusOK)
		h.as(admin).get(path).expect(http.StatusOK)
	}
	for _, path := range []string{"/api/admin/transactions/court-credit", "/api/admin/transactions/shuttle-purchase", "/api/admin/transactions/topup"} {
		h.as(player).post(path, map[string]any{"amount_cents": 100, "units": 12, "user_id": player.ID}).expect(http.StatusForbidden)
	}
	var body struct {
		Items []struct {
			UserID   string `json:"user_id"`
			Category string `json:"category"`
		} `json:"items"`
		Total int `json:"total"`
	}
	h.as(player).get("/api/accounts/entries").expect(http.StatusOK).decode(&body)
	if body.Total != 1 || body.Items[0].UserID != player.ID.String() {
		t.Fatalf("default scope %+v", body)
	}
	h.as(player).get("/api/accounts/entries?scope=all&type=topup&limit=1&offset=1").expect(http.StatusOK).decode(&body)
	if body.Total != 2 || len(body.Items) != 1 || body.Items[0].Category != "topup" {
		t.Fatalf("filters %+v", body)
	}
	h.as(player).get("/api/accounts/entries?scope=invalid").expect(http.StatusBadRequest)
	h.as(player).get("/api/accounts/entries?type=invalid").expect(http.StatusBadRequest)
}

func TestPersonalSpendOnlyReturnsSignedInMembersCharges(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID), map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}).expect(http.StatusCreated)
	var spend services.PersonalSpend
	h.as(player).get("/api/accounts/me/spend?scope=all&user_id=" + admin.ID.String()).expect(http.StatusOK).decode(&spend)
	if spend.AllTimeCents != 10167 {
		t.Fatalf("personal spend %+v", spend)
	}
	h.as(admin).get("/api/accounts/me/spend?user_id=" + player.ID.String()).expect(http.StatusOK).decode(&spend)
	if spend.AllTimeCents != 0 || spend.YTDCents != 0 || spend.RecordedFrom != nil {
		t.Fatalf("admin request leaked another member's charges: %+v", spend)
	}
}

func TestLedgerActivityReturnsWrappedEntriesAndFilters(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	topup(t, h, admin, admin, 1000)
	topup(t, h, admin, player, 5000)
	var body struct {
		Items []struct {
			Entry *struct {
				UserID   string `json:"user_id"`
				Category string `json:"category"`
			} `json:"entry"`
			Game interface{} `json:"game"`
		} `json:"items"`
		Total int `json:"total"`
	}
	h.as(player).get("/api/accounts/activity").expect(http.StatusOK).decode(&body)
	if body.Total != 1 || body.Items[0].Entry == nil || body.Items[0].Entry.UserID != player.ID.String() {
		t.Fatalf("mine %+v", body)
	}
	h.as(player).get("/api/accounts/activity?scope=all&type=topup&limit=1&offset=1").expect(http.StatusOK).decode(&body)
	if body.Total != 2 || len(body.Items) != 1 || body.Items[0].Entry.Category != "topup" || body.Items[0].Game != nil {
		t.Fatalf("topups %+v", body)
	}
	h.as(player).get("/api/accounts/activity?scope=invalid").expect(http.StatusBadRequest)
	h.as(player).get("/api/accounts/activity?type=invalid").expect(http.StatusBadRequest)
}
