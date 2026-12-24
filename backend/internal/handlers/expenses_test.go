package handlers

import (
	"fmt"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
	"net/http"
	"strings"
	"testing"
)

func TestCancelUnplayedHTTP(t *testing.T) {
	h := newHarness(t)
	mountExpenses(h)
	admin, player, pending := makeAdmin(t), makePlayer(t), makePending(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/expense/cancel", session.ID)
	for _, tc := range []struct {
		user   *models.User
		status int
	}{{nil, 401}, {pending, 403}, {player, 403}} {
		h.as(tc.user).post(path, map[string]any{}).expect(tc.status)
	}
	for _, body := range []map[string]any{{"reason": 5}, {"reason": strings.Repeat("界", 1001)}, {"unexpected": true}} {
		h.as(admin).post(path, body).expect(400)
	}
	h.as(admin).post("/api/admin/sessions/invalid/expense/cancel", map[string]any{}).expect(400)
	h.as(admin).post("/api/admin/sessions/00000000-0000-0000-0000-000000000001/expense/cancel", map[string]any{}).expect(404)
	var cancelled models.Session
	h.as(admin).post(path, map[string]any{"reason": "  No courts  "}).expect(200).decode(&cancelled)
	if cancelled.Status != models.SessionStatusCancelled || cancelled.CancellationReason != "No courts" {
		t.Fatalf("unexpected cancellation: %+v", cancelled)
	}
	h.as(admin).post(path, map[string]any{}).expect(200).decode(&cancelled)
	if cancelled.CancellationReason != "No courts" {
		t.Fatal("retry overwrote original reason")
	}
	var pendingExpenses struct {
		Total int `json:"total"`
	}
	h.as(player).get("/api/sessions/unsettled").expect(200).decode(&pendingExpenses)
	if pendingExpenses.Total != 0 {
		t.Fatal("cancelled session still needs expenses")
	}
}

func TestCancelUnplayedHTTPRejectsRecordedExpense(t *testing.T) {
	h := newHarness(t)
	mountExpenses(h)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/expense", session.ID)
	body := map[string]any{"total_hours": 2, "shuttles_used": 0, "participant_ids": []string{player.ID.String()}}
	var preview services.ExpensePreview
	h.as(admin).post(path+"/preview", body).expect(200).decode(&preview)
	body["expected_preview"] = preview.Fingerprint
	h.as(admin).post(path, body).expect(201)
	h.as(admin).post(path+"/cancel", map[string]any{}).expect(409)
}

func mountExpenses(h *harness) {
	ledger := services.NewLedgerService()
	expenses := services.NewExpenseService(services.NewSettlementService(ledger), ledger)
	NewExpenseHandler(expenses).RegisterRoutes(h.router.Group("/api"))
	NewAssistantHandler(services.NewAssistantService(nil, nil, expenses, ledger)).RegisterRoutes(h.router.Group("/api"))
}
func TestExpenseRoutePermissions(t *testing.T) {
	h := newHarness(t)
	mountExpenses(h)
	admin := makeAdmin(t)
	player := makePlayer(t)
	pending := makePending(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/expense/preview", session.ID)
	for _, user := range []*models.User{nil, pending, player} {
		status := 403
		if user == nil {
			status = 401
		}
		h.as(user).post(path, map[string]any{}).expect(status)
	}
	h.as(player).get("/api/sessions/unsettled").expect(200)
	h.as(pending).get("/api/sessions/unsettled").expect(403)
	h.as(nil).get("/api/assistant/status").expect(401)
	h.as(pending).post("/api/assistant/messages", map[string]any{}).expect(403)
	h.as(player).get("/api/assistant/status").expect(200)
	h.as(player).post("/api/assistant/messages", map[string]any{"messages": []map[string]string{{"role": "user", "content": "Hello"}}}).expect(503)
	h.as(player).post(fmt.Sprintf("/api/admin/sessions/%s/expense", session.ID), map[string]any{}).expect(403)
}
func TestExpenseHTTPPreviewConfirm(t *testing.T) {
	h := newHarness(t)
	mountExpenses(h)
	admin := makeAdmin(t)
	player := makePlayer(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/expense", session.ID)
	body := map[string]any{"total_hours": 3, "shuttles_used": 8, "participant_ids": []string{player.ID.String()}}
	var preview services.ExpensePreview
	h.as(admin).post(path+"/preview", body).expect(200).decode(&preview)
	if preview.Fingerprint == "" || preview.Settlement.Totals.ShuttleUnits != 8 {
		t.Fatal("invalid preview")
	}
	body["expected_preview"] = preview.Fingerprint
	h.as(admin).post(path, body).expect(http.StatusCreated)
	h.as(admin).post(path, body).expect(409)
}
func TestExpenseRejectsBadJSON(t *testing.T) {
	h := newHarness(t)
	mountExpenses(h)
	admin := makeAdmin(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/expense/preview", session.ID)
	for _, body := range []map[string]any{{"shuttles_used": 2.5, "total_hours": 2}, {"shuttles_used": 8, "total_hours": 2, "extra_field": true}, {"participant_ids": []string{"invalid"}}} {
		h.as(admin).post(path, body).expect(400)
	}
}

func TestExpenseHTTPHonoursExtraHourGroup(t *testing.T) {
	h := newHarness(t)
	mountExpenses(h)
	admin := makeAdmin(t)
	stayed, left := makePlayer(t), makePlayer(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/expense", session.ID)
	body := map[string]any{"total_hours": 3, "shuttles_used": 8, "participant_ids": []string{stayed.ID.String(), left.ID.String()}, "extra_participant_ids": []string{stayed.ID.String()}}
	var preview services.ExpensePreview
	h.as(admin).post(path+"/preview", body).expect(200).decode(&preview)
	if preview.Settlement.Bands["extra"].Heads != 1 {
		t.Fatal("extra-hour group was ignored")
	}
	body["expected_preview"] = preview.Fingerprint
	h.as(admin).post(path, body).expect(201)
	var view services.SettlementView
	h.as(stayed).get(fmt.Sprintf("/api/sessions/%s/settlement", session.ID)).expect(200).decode(&view)
	for _, line := range view.Lines {
		if line.UserID == left.ID && line.InExtra {
			t.Fatal("history charged the early leaver for the extra hour")
		}
	}
}
