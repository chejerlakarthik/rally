package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
	"github.com/weekday-masters/backend/internal/utils"
)

// pastSession creates a session that has already finished, stocked and funded so
// it can actually be settled.
func pastSession(t *testing.T, h *harness, admin *models.User) *models.Session {
	t.Helper()

	session := models.Session{
		Title:        "Tuesday Social",
		SessionDate:  utils.NowInSydney().AddDate(0, 0, -1),
		StartTime:    "20:00",
		EndTime:      "22:00",
		Courts:       1,
		RSVPDeadline: utils.NowInSydney().AddDate(0, 0, -4),
		Status:       models.SessionStatusOpen,
		CreatedBy:    admin.ID,
	}
	if err := database.DB.Create(&session).Error; err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Fund the club so settlement is not the thing that runs it dry.
	h.as(admin).post("/api/admin/transactions/topup", map[string]any{
		"request_id": uuid.NewString(), "user_id": admin.ID.String(), "amount_cents": 100000,
	}).expect(http.StatusCreated)
	h.as(admin).post("/api/admin/transactions/court-credit", map[string]any{
		"request_id": uuid.NewString(), "amount_cents": 50000,
	}).expect(http.StatusCreated)
	h.as(admin).post("/api/admin/transactions/shuttle-purchase", map[string]any{
		"request_id": uuid.NewString(), "units": 24, "amount_cents": 10000,
	}).expect(http.StatusCreated)

	return &session
}

type previewBody struct {
	Bands map[string]struct {
		Hours        float64 `json:"hours"`
		CourtCents   int64   `json:"court_cents"`
		ShuttleUnits int     `json:"shuttle_units"`
		ShuttleCents int64   `json:"shuttle_cents"`
		TotalCents   int64   `json:"total_cents"`
		Heads        int     `json:"heads"`
	} `json:"bands"`
	Totals struct {
		CourtCents   int64 `json:"court_cents"`
		ShuttleCents int64 `json:"shuttle_cents"`
		ChargedCents int64 `json:"charged_cents"`
		SurplusCents int64 `json:"surplus_cents"`
	} `json:"totals"`
	Lines []struct {
		UserID      string `json:"user_id"`
		Name        string `json:"name"`
		GuestName   string `json:"guest_name"`
		AmountCents int64  `json:"amount_cents"`
	} `json:"lines"`
	StockAfter struct {
		Units       int   `json:"units"`
		AmountCents int64 `json:"amount_cents"`
	} `json:"stock_after"`
}

// Preview must write nothing, so the form can call it on every keystroke.
func TestPreviewSettlementWritesNothing(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := pastSession(t, h, admin)

	body := map[string]any{
		"lines": []map[string]any{
			{"user_id": player.ID.String(), "in_base": true},
		},
	}

	var preview previewBody
	h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settlement/preview", session.ID), body).
		expect(http.StatusOK).decode(&preview)

	if preview.Totals.ChargedCents != 10167 {
		t.Errorf("charged = %d, want 10167", preview.Totals.ChargedCents)
	}

	var settlements int64
	database.DB.Model(&models.Settlement{}).Count(&settlements)
	if settlements != 0 {
		t.Errorf("preview wrote %d settlements", settlements)
	}
}

func TestSettleSessionChargesTheParticipants(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := pastSession(t, h, admin)

	body := map[string]any{
		"lines": []map[string]any{
			{"user_id": player.ID.String(), "in_base": true},
		},
	}
	path := fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID)

	body = reviewedSettlement(t, h, admin, session.ID, body)
	h.as(admin).post(path, body).expect(http.StatusCreated)

	var balance struct {
		BalanceCents int64 `json:"balance_cents"`
	}
	h.as(player).get("/api/accounts/me").expect(http.StatusOK).decode(&balance)
	if balance.BalanceCents != -10167 {
		t.Errorf("player balance = %d, want -10167", balance.BalanceCents)
	}

	// Settling twice is refused with a code the frontend can act on.
	conflict := h.as(admin).post(path, body).expect(http.StatusConflict).ledgerError()
	if conflict.Code != "session_already_settled" {
		t.Errorf("code = %q, want session_already_settled", conflict.Code)
	}
}

// The shortfall must arrive as structured detail, not prose — the form needs the
// numbers to offer recording the missing purchase.
func TestSettleReportsAShuttleShortfallWithNumbers(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)

	session := models.Session{
		Title:        "Underprovisioned",
		SessionDate:  utils.NowInSydney().AddDate(0, 0, -1),
		StartTime:    "20:00",
		EndTime:      "22:00",
		Courts:       1,
		RSVPDeadline: utils.NowInSydney().AddDate(0, 0, -4),
		Status:       models.SessionStatusOpen,
		CreatedBy:    admin.ID,
	}
	if err := database.DB.Create(&session).Error; err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}
	// No preview exists to review: costing fails with this same shortfall. The
	// fingerprint is well-formed so the request reaches costing.
	body["expected_preview"] = strings.Repeat("0", 64)
	failure := h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID), body).
		expect(http.StatusUnprocessableEntity).ledgerError()

	if failure.Code != "shuttle_stock_short" {
		t.Fatalf("code = %q, want shuttle_stock_short", failure.Code)
	}
	if failure.Details["required_units"] != float64(10) {
		t.Errorf("required_units = %v, want 10", failure.Details["required_units"])
	}
	if failure.Details["available_units"] != float64(0) {
		t.Errorf("available_units = %v, want 0", failure.Details["available_units"])
	}
}

func TestSettleRefusesACancelledSession(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := pastSession(t, h, admin)

	database.DB.Model(&models.Session{}).Where("id = ?", session.ID).
		Update("status", models.SessionStatusCancelled)

	failure := settleReviewed(t, h, admin, session.ID, map[string]any{"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}}}).expect(http.StatusUnprocessableEntity).ledgerError()

	if failure.Code != "not_settleable" {
		t.Errorf("code = %q, want not_settleable", failure.Code)
	}
}

// History lists finished sessions, settled or not — an uncosted one is exactly
// what the admin needs to see.
func TestSessionHistoryIncludesUnsettledSessions(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	settled := pastSession(t, h, admin)

	settleReviewed(t, h, admin, settled.ID, map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}).expect(http.StatusCreated)

	unsettled := models.Session{
		Title:        "Not costed yet",
		SessionDate:  utils.NowInSydney().AddDate(0, 0, -8),
		StartTime:    "20:00",
		EndTime:      "22:00",
		Courts:       1,
		RSVPDeadline: utils.NowInSydney().AddDate(0, 0, -11),
		Status:       models.SessionStatusOpen,
		CreatedBy:    admin.ID,
	}
	if err := database.DB.Create(&unsettled).Error; err != nil {
		t.Fatal(err)
	}

	var body struct {
		Items []struct {
			SessionID   string `json:"session_id"`
			Title       string `json:"title"`
			Settled     bool   `json:"settled"`
			TotalCents  int64  `json:"total_cents"`
			PlayerCount int    `json:"player_count"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	h.as(player).get("/api/sessions/history").expect(http.StatusOK).decode(&body)

	if body.Total != 2 {
		t.Fatalf("total = %d, want 2", body.Total)
	}

	byID := map[string]bool{}
	for _, item := range body.Items {
		byID[item.SessionID] = item.Settled
	}
	if !byID[settled.ID.String()] {
		t.Error("the settled session is not marked settled")
	}
	if byID[unsettled.ID.String()] {
		t.Error("the uncosted session is marked settled")
	}
}

// A member can check the split they were part of.
func TestSessionSettlementIsReadableByAnyMember(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	other := makePlayer(t)
	session := pastSession(t, h, admin)

	settleReviewed(t, h, admin, session.ID, map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}).expect(http.StatusCreated)

	var view struct {
		Session struct {
			Title string `json:"title"`
		} `json:"session"`
		Rates struct {
			BaseRateCents int64 `json:"base_rate_cents"`
		} `json:"rates"`
		Totals struct {
			ChargedCents int64 `json:"charged_cents"`
		} `json:"totals"`
		Lines []struct {
			Name        string `json:"name"`
			AmountCents int64  `json:"amount_cents"`
		} `json:"lines"`
	}
	// Read as someone who was not even in the session.
	h.as(other).get(fmt.Sprintf("/api/sessions/%s/settlement", session.ID)).
		expect(http.StatusOK).decode(&view)

	if view.Totals.ChargedCents != 10167 {
		t.Errorf("charged = %d, want 10167", view.Totals.ChargedCents)
	}
	if view.Rates.BaseRateCents != 3000 {
		t.Errorf("rate = %d, want the snapshotted 3000", view.Rates.BaseRateCents)
	}
	if len(view.Lines) != 1 {
		t.Errorf("got %d lines, want 1", len(view.Lines))
	}
}

func TestSessionSettlementIsNotFoundBeforeSettling(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := pastSession(t, h, admin)

	h.as(player).get(fmt.Sprintf("/api/sessions/%s/settlement", session.ID)).
		expect(http.StatusNotFound)
	h.as(player).get("/api/sessions/not-a-uuid/settlement").
		expect(http.StatusBadRequest)
}

// Reversing frees the session to be settled again.
func TestReverseSettlementAllowsResettling(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := pastSession(t, h, admin)

	var created struct {
		Settlement struct {
			ID string `json:"id"`
		} `json:"settlement"`
	}
	settleReviewed(t, h, admin, session.ID, map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}).expect(http.StatusCreated).decode(&created)

	h.as(admin).post(fmt.Sprintf("/api/admin/settlements/%s/reverse", created.Settlement.ID),
		map[string]any{"description": "wrong player list"}).expect(http.StatusCreated)

	var balance struct {
		BalanceCents int64 `json:"balance_cents"`
	}
	h.as(player).get("/api/accounts/me").expect(http.StatusOK).decode(&balance)
	if balance.BalanceCents != 0 {
		t.Errorf("balance after reversal = %d, want 0", balance.BalanceCents)
	}

	settleReviewed(t, h, admin, session.ID, map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}).expect(http.StatusCreated)
}

func TestSettlementRejectsMalformedIDs(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	h.as(admin).post("/api/admin/sessions/not-a-uuid/settle", nil).expect(http.StatusBadRequest)
	h.as(admin).post("/api/admin/sessions/not-a-uuid/settlement/preview", nil).expect(http.StatusBadRequest)
	h.as(admin).post("/api/admin/settlements/not-a-uuid/reverse", nil).expect(http.StatusBadRequest)
}

func TestHistoricalSettlementQueryKeepsOriginalAfterReversal(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	var first struct {
		Settlement models.Settlement `json:"settlement"`
	}
	body := map[string]any{"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}}}
	settleReviewed(t, h, admin, session.ID, body).expect(http.StatusCreated).decode(&first)
	h.as(admin).post("/api/admin/settlements/"+first.Settlement.ID.String()+"/reverse", nil).expect(http.StatusBadRequest)
	// A readable body with no reason is refused by the reason rule, not the decoder.
	if got := h.as(admin).post("/api/admin/settlements/"+first.Settlement.ID.String()+"/reverse", map[string]any{}).
		expect(http.StatusBadRequest).ledgerError(); got.Code != "reason_required" {
		t.Errorf("code = %q, want reason_required", got.Code)
	}
	h.as(admin).post("/api/admin/settlements/"+first.Settlement.ID.String()+"/reverse", map[string]any{"reason": "wrong night"}).expect(http.StatusCreated)
	settleReviewed(t, h, admin, session.ID, body).expect(http.StatusCreated)
	var original services.SettlementView
	path := "/api/sessions/" + session.ID.String() + "/settlement?settlement_id=" + first.Settlement.ID.String()
	h.as(player).get(path).expect(http.StatusOK).decode(&original)
	if original.ReversedAt == nil || original.SettlementID == nil || *original.SettlementID != first.Settlement.ID {
		t.Fatal("receipt resolved replacement split")
	}
	h.as(player).get("/api/sessions/" + session.ID.String() + "/settlement?settlement_id=bad").expect(http.StatusBadRequest)
	other := pastSession(t, h, admin)
	h.as(player).get("/api/sessions/" + other.ID.String() + "/settlement?settlement_id=" + first.Settlement.ID.String()).expect(http.StatusNotFound)
}

// The transaction endpoint must not undo money without freeing the session.
func TestGenericSessionReversalAllowsResettling(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	input := map[string]any{"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}}}
	var created struct {
		Settlement models.Settlement `json:"settlement"`
	}
	settleReviewed(t, h, admin, session.ID, input).
		expect(http.StatusCreated).decode(&created)
	var inverse models.Transaction
	h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/reverse", created.Settlement.TransactionID),
		map[string]any{"reason": "wrong attendance", "request_id": uuid.NewString()}).expect(http.StatusCreated).decode(&inverse)
	if inverse.ReversesTransactionID == nil || *inverse.ReversesTransactionID != created.Settlement.TransactionID {
		t.Fatalf("missing original link: %+v", inverse)
	}
	var reversed models.Settlement
	if err := database.DB.First(&reversed, "id = ?", created.Settlement.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reversed.ReversedAt == nil || reversed.ReversedBy == nil || *reversed.ReversedBy != admin.ID {
		t.Fatalf("generic reversal did not mark settlement reversed: %+v", reversed)
	}
	if inverse.CorrectionReason != "wrong attendance" || inverse.MoneyOperationID == nil {
		t.Fatalf("reversal lost its reason or operation: %+v", inverse)
	}
	body := h.as(admin).post(fmt.Sprintf("/api/admin/settlements/%s/reverse", created.Settlement.ID), map[string]any{"reason": "again"}).
		expect(http.StatusConflict).ledgerError()
	if body.Code != "transaction_already_reversed" {
		t.Fatalf("unexpected duplicate code: %s", body.Code)
	}
	body = h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/reverse", inverse.ID), map[string]any{"reason": "again", "request_id": uuid.NewString()}).
		expect(http.StatusUnprocessableEntity).ledgerError()
	if body.Code != "not_correctable" {
		t.Fatalf("unexpected inverse reversal code: %s", body.Code)
	}
	settleReviewed(t, h, admin, session.ID, input).
		expect(http.StatusCreated)
	// An old transaction must not undo the newly settled version.
	body = h.as(admin).post(fmt.Sprintf("/api/admin/transactions/%s/reverse", created.Settlement.TransactionID), map[string]any{"reason": "again", "request_id": uuid.NewString()}).
		expect(http.StatusConflict).ledgerError()
	if body.Code != "not_current" {
		t.Fatalf("unexpected stale reversal code: %s", body.Code)
	}
	var live int64
	if err := database.DB.Model(&models.Settlement{}).Where("session_id = ? AND reversed_at IS NULL", session.ID).Count(&live).Error; err != nil || live != 1 {
		t.Fatalf("live settlements = %d: %v", live, err)
	}
}

func TestReversalRoutesRequireApprovedAdmin(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	var created struct {
		Settlement models.Settlement `json:"settlement"`
	}
	settleReviewed(t, h, admin, session.ID, map[string]any{"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}}}).
		expect(http.StatusCreated).decode(&created)
	paths := []string{
		fmt.Sprintf("/api/admin/transactions/%s/reverse", created.Settlement.TransactionID),
		fmt.Sprintf("/api/admin/settlements/%s/reverse", created.Settlement.ID),
	}
	for _, actor := range []struct {
		user *models.User
		want int
	}{
		{nil, http.StatusUnauthorized},
		{player, http.StatusForbidden},
		{makeUser(t, models.RoleAdmin, models.MembershipPending), http.StatusForbidden},
		{makeUser(t, models.RoleAdmin, models.MembershipRemoved), http.StatusForbidden},
	} {
		for _, path := range paths {
			h.as(actor.user).post(path, map[string]any{"reason": "not authorized", "request_id": uuid.NewString()}).expect(actor.want)
		}
	}
	var inverses int64
	if err := database.DB.Model(&models.Transaction{}).Where("reverses_transaction_id = ?", created.Settlement.TransactionID).Count(&inverses).Error; err != nil || inverses != 0 {
		t.Fatalf("unauthorized reversal wrote money: %d inverses, %v", inverses, err)
	}
	var unchanged models.Settlement
	if err := database.DB.First(&unchanged, "id = ?", created.Settlement.ID).Error; err != nil {
		t.Fatal(err)
	}
	if unchanged.ReversedAt != nil || unchanged.ReversedBy != nil {
		t.Fatal("unauthorized reversal changed settlement status")
	}
}

func TestSettleSessionUsesReviewedShuttleCount(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s", session.ID)
	body := map[string]any{
		"lines":           []map[string]any{{"user_id": admin.ID.String(), "in_base": true}},
		"actual_shuttles": 0,
	}
	var preview services.SettlementPreview
	h.as(admin).post(path+"/settlement/preview", body).expect(http.StatusOK).decode(&preview)
	if preview.Totals.ShuttleUnits != 0 || preview.Totals.ChargedCents != 6000 {
		t.Fatalf("unexpected zero-count preview: %+v", preview.Totals)
	}
	body["expected_preview"] = preview.Fingerprint
	body["actual_shuttles"] = 1
	if got := h.as(admin).post(path+"/settle", body).expect(http.StatusConflict).ledgerError(); got.Code != "preview_changed" {
		t.Fatalf("changed count: %+v", got)
	}
	body["actual_shuttles"] = 0
	h.as(admin).post(path+"/settle", body).expect(http.StatusCreated)
}

func TestHourlySettlementBindsReviewToSelectedHours(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s", session.ID)
	guest := map[string]any{"user_id": admin.ID, "guest_name": "Guest", "hours_played": []int{1}}
	body := map[string]any{"actual_shuttles": 0, "lines": []map[string]any{
		{"user_id": admin.ID, "hours_played": []int{1, 2}}, guest,
	}}
	var preview services.SettlementPreview
	h.as(admin).post(path+"/settlement/preview", body).expect(http.StatusOK).decode(&preview)
	if len(preview.HourBands) != 2 || preview.Lines[1].AmountCents != 1500 {
		t.Fatal(preview)
	}
	body["expected_preview"] = preview.Fingerprint
	guest["hours_played"] = []int{2}
	if got := h.as(admin).post(path+"/settle", body).expect(http.StatusConflict).ledgerError(); got.Code != "preview_changed" {
		t.Fatal(got)
	}
	guest["hours_played"] = []int{1}
	h.as(admin).post(path+"/settle", body).expect(http.StatusCreated)
}

func TestSettlementIDReversalReplaysAcrossEntryPoints(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	input := map[string]any{"lines": []map[string]any{{"user_id": player.ID, "in_base": true}}}
	var preview services.SettlementPreview
	h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settlement/preview", session.ID), input).
		expect(http.StatusOK).decode(&preview)
	input["expected_preview"] = preview.Fingerprint
	var created struct {
		Settlement models.Settlement `json:"settlement"`
	}
	h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID), input).
		expect(http.StatusCreated).decode(&created)

	legacy := fmt.Sprintf("/api/admin/settlements/%s/reverse", created.Settlement.ID)
	generic := fmt.Sprintf("/api/admin/transactions/%s/reverse", created.Settlement.TransactionID)
	body := map[string]any{"reason": "Correct the roster", "request_id": uuid.New()}
	var first models.Transaction
	h.as(admin).post(legacy, body).expect(http.StatusCreated).decode(&first)
	for _, path := range []string{legacy, generic} {
		var replay models.Transaction
		h.as(admin).post(path, body).expect(http.StatusCreated).decode(&replay)
		if replay.ID != first.ID || replay.CorrectionReason != first.CorrectionReason {
			t.Fatalf("replay at %s returned a different reversal", path)
		}
	}
	body["reason"] = "Different reason"
	h.as(admin).post(legacy, body).expect(http.StatusConflict)
	var count int64
	if err := database.DB.Model(&models.Transaction{}).Where("reverses_transaction_id = ?", created.Settlement.TransactionID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("reversal count = %d, err = %v", count, err)
	}
}

func TestSessionHistoryFiltersByPlayDateAndRejectsBadDates(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	player := makePlayer(t)
	for _, date := range []string{"2024-11-10", "2024-11-12", "2024-11-14"} {
		day, err := time.Parse("2006-01-02", date)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := services.NewSessionService().CreateSession(services.CreateSessionInput{
			Title: "Game " + date, SessionDate: day, StartTime: "20:00", EndTime: "22:00", Courts: 1, CreatedBy: admin.ID,
		}); err != nil {
			t.Fatal(err)
		}
	}

	var body struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	h.as(player).get("/api/sessions/history?from=2024-11-11&to=2024-11-12").expect(http.StatusOK).decode(&body)
	if body.Total != 1 || len(body.Items) != 1 || body.Items[0].Title != "Game 2024-11-12" {
		t.Fatalf("filtered history = %+v", body)
	}
	h.as(player).get("/api/sessions/history?from=2024-11-12&to=2024-11-12&limit=1&offset=1").expect(http.StatusOK).decode(&body)
	if body.Total != 1 || len(body.Items) != 0 {
		t.Fatalf("page past the end of a filter = %+v", body)
	}
	h.as(player).get("/api/sessions/history?from=&to=").expect(http.StatusOK).decode(&body)
	if body.Total != 3 {
		t.Fatalf("empty filters must not filter: %+v", body)
	}

	for _, query := range []string{
		"from=12-11-2024", "to=2024-13-01", "from=2024-11-12T00:00:00Z", "to=yesterday", "from=2024-02-30",
		"from=2024-11-13&to=2024-11-12",
	} {
		var failure struct {
			Code string `json:"code"`
		}
		h.as(player).get("/api/sessions/history?" + query).expect(http.StatusBadRequest).decode(&failure)
		if failure.Code != "bad_request" {
			t.Errorf("%s: code = %q, want bad_request", query, failure.Code)
		}
	}
}
