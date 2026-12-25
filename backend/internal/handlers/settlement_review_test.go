package handlers

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
)

// KAR-9 and KAR-10: a money write must reject every body it cannot read in
// full, and a settlement must name the preview the admin reviewed.

// reviewedSettlement previews the input and returns a copy that carries the
// fingerprint, which is what the settlement form sends when Settle is pressed.
func reviewedSettlement(t *testing.T, h *harness, admin *models.User, sessionID uuid.UUID, input map[string]any) map[string]any {
	t.Helper()
	var preview services.SettlementPreview
	h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settlement/preview", sessionID), input).
		expect(http.StatusOK).decode(&preview)
	if len(preview.Fingerprint) != 64 {
		t.Fatalf("preview fingerprint = %q, want 64 characters", preview.Fingerprint)
	}
	reviewed := maps.Clone(input)
	if reviewed == nil {
		reviewed = map[string]any{}
	}
	reviewed["expected_preview"] = preview.Fingerprint
	return reviewed
}

// settleReviewed previews, then settles with the returned fingerprint.
func settleReviewed(t *testing.T, h *harness, admin *models.User, sessionID uuid.UUID, input map[string]any) *response {
	t.Helper()
	body := reviewedSettlement(t, h, admin, sessionID, input)
	return h.as(admin).post(fmt.Sprintf("/api/admin/sessions/%s/settle", sessionID), body)
}

// moneyState is everything a rejected write must leave alone.
type moneyState struct {
	Transactions, Entries, Settlements int64
	StockUnits                         int
	StockCents                         int64
}

func readMoneyState(t *testing.T) moneyState {
	t.Helper()
	var state moneyState
	for model, into := range map[any]*int64{
		&models.Transaction{}: &state.Transactions,
		&models.LedgerEntry{}: &state.Entries,
		&models.Settlement{}:  &state.Settlements,
	} {
		if err := database.DB.Model(model).Count(into).Error; err != nil {
			t.Fatalf("failed to count %T: %v", model, err)
		}
	}
	stock, err := services.NewLedgerService().StockPosition(nil)
	if err != nil {
		t.Fatalf("failed to read shuttle stock: %v", err)
	}
	state.StockUnits, state.StockCents = stock.Units, stock.ValueCents
	return state
}

func TestSettleRejectsUnreadableOrUnreviewedBodies(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID)
	line := fmt.Sprintf(`"lines":[{"user_id":%q,"in_base":true}]`, player.ID)
	reviewed := reviewedSettlement(t, h, admin, session.ID, map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	})
	fingerprint := reviewed["expected_preview"].(string)
	valid := fmt.Sprintf(`{%s,"expected_preview":%q}`, line, fingerprint)
	before := readMoneyState(t)

	for _, tc := range []struct {
		name, body, code string
	}{
		{"empty body", ``, "bad_request"},
		{"whitespace only", " \n", "bad_request"},
		{"broken JSON", `{"lines":[`, "bad_request"},
		{"wrong type", `{"extra_hours":"invalid"}`, "bad_request"},
		{"wrong type with a valid fingerprint", fmt.Sprintf(`{%s,"expected_preview":%q,"extra_hours":"invalid"}`, line, fingerprint), "bad_request"},
		{"trailing JSON", valid + `{}`, "bad_request"},
		{"trailing text", valid + ` x`, "bad_request"},
		{"missing expected_preview", `{` + line + `}`, "preview_required"},
		{"empty expected_preview", `{` + line + `,"expected_preview":""}`, "preview_required"},
		{"short expected_preview", `{` + line + `,"expected_preview":"abc123"}`, "preview_required"},
		{"uppercase expected_preview", fmt.Sprintf(`{%s,"expected_preview":%q}`, line, strings.ToUpper(fingerprint)), "preview_required"},
		{"non-hex expected_preview", fmt.Sprintf(`{%s,"expected_preview":%q}`, line, strings.Repeat("z", 64)), "preview_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := h.as(admin).postRaw(path, tc.body).expect(http.StatusBadRequest).ledgerError()
			if got.Code != tc.code || got.Message == "" {
				t.Errorf("error = %+v, want code %q with a message", got, tc.code)
			}
			if after := readMoneyState(t); after != before {
				t.Errorf("rejected settle changed money: before %+v, after %+v", before, after)
			}
		})
	}

	// The same reviewed body, sent whole and alone, still settles.
	h.as(admin).postRaw(path, valid).expect(http.StatusCreated)
}

// A purchase between review and Settle changes what a shuttle costs, so the
// figures the admin approved are no longer the figures that would be posted.
func TestSettleRejectsAStaleFingerprintThenAcceptsAFreshOne(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	path := fmt.Sprintf("/api/admin/sessions/%s/settle", session.ID)
	input := map[string]any{"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}}}

	stale := reviewedSettlement(t, h, admin, session.ID, input)
	h.as(admin).post("/api/admin/transactions/shuttle-purchase", map[string]any{
		"units": 12, "amount_cents": 9000, "request_id": uuid.NewString(),
	}).expect(http.StatusCreated)
	before := readMoneyState(t)

	if got := h.as(admin).post(path, stale).expect(http.StatusConflict).ledgerError(); got.Code != "preview_changed" {
		t.Fatalf("code = %q, want preview_changed", got.Code)
	}
	if after := readMoneyState(t); after != before {
		t.Fatalf("stale settle changed money: before %+v, after %+v", before, after)
	}

	settleReviewed(t, h, admin, session.ID, input).expect(http.StatusCreated)
	after := readMoneyState(t)
	if after.Settlements != before.Settlements+1 || after.Transactions != before.Transactions+1 {
		t.Fatalf("fresh settle did not post once: before %+v, after %+v", before, after)
	}
}

func TestPreviewSettlementAllowsOnlyAnEmptyOrWholeBody(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	if err := database.DB.Create(&models.RSVP{SessionID: session.ID, UserID: player.ID, Status: models.RSVPStatusIn}).Error; err != nil {
		t.Fatalf("failed to create RSVP: %v", err)
	}
	path := fmt.Sprintf("/api/admin/sessions/%s/settlement/preview", session.ID)
	before := readMoneyState(t)

	// The explicit read rule: no body means the default preview.
	var preview services.SettlementPreview
	h.as(admin).postRaw(path, ``).expect(http.StatusOK).decode(&preview)
	if len(preview.Lines) != 1 || len(preview.Fingerprint) != 64 {
		t.Fatalf("default preview = %+v", preview)
	}

	for name, body := range map[string]string{
		"broken JSON":   `{"lines":[`,
		"wrong type":    `{"extra_hours":"invalid"}`,
		"trailing JSON": `{}{}`,
		"trailing text": `{} x`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := h.as(admin).postRaw(path, body).expect(http.StatusBadRequest).ledgerError(); got.Code != "bad_request" {
				t.Errorf("code = %q, want bad_request", got.Code)
			}
		})
	}
	if after := readMoneyState(t); after != before {
		t.Fatalf("preview changed money: before %+v, after %+v", before, after)
	}
}

func TestReverseRoutesRejectUnreadableBodies(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	session := pastSession(t, h, admin)
	var created struct {
		Settlement models.Settlement `json:"settlement"`
	}
	settleReviewed(t, h, admin, session.ID, map[string]any{
		"lines": []map[string]any{{"user_id": player.ID.String(), "in_base": true}},
	}).expect(http.StatusCreated).decode(&created)
	before := readMoneyState(t)
	valid := fmt.Sprintf(`{"reason":"wrong night","request_id":%q}`, uuid.NewString())

	for route, path := range map[string]string{
		"settlement reverse":  fmt.Sprintf("/api/admin/settlements/%s/reverse", created.Settlement.ID),
		"transaction reverse": fmt.Sprintf("/api/admin/transactions/%s/reverse", created.Settlement.TransactionID),
	} {
		for name, body := range map[string]string{
			"empty body":    ``,
			"broken JSON":   `{"reason":"wrong night"`,
			"wrong type":    `{"reason":42}`,
			"trailing JSON": valid + `{}`,
			"trailing text": valid + ` x`,
		} {
			t.Run(route+"/"+name, func(t *testing.T) {
				if got := h.as(admin).postRaw(path, body).expect(http.StatusBadRequest).ledgerError(); got.Code != "bad_request" {
					t.Errorf("code = %q, want bad_request", got.Code)
				}
				var reversals int64
				if err := database.DB.Model(&models.Transaction{}).
					Where("reverses_transaction_id = ?", created.Settlement.TransactionID).Count(&reversals).Error; err != nil || reversals != 0 {
					t.Errorf("rejected reversal posted %d reversals: %v", reversals, err)
				}
				var settlement models.Settlement
				if err := database.DB.First(&settlement, "id = ?", created.Settlement.ID).Error; err != nil || settlement.ReversedAt != nil {
					t.Errorf("rejected reversal marked the settlement reversed: %v", err)
				}
				if after := readMoneyState(t); after != before {
					t.Errorf("rejected reversal changed money: before %+v, after %+v", before, after)
				}
			})
		}
	}
}

// Amend shares the reversal decoder, so the same rule holds: a write that is
// empty, broken or followed by more content posts nothing.
func TestAmendRejectsUnreadableBodies(t *testing.T) {
	h := newHarness(t)
	admin, player := makeAdmin(t), makePlayer(t)
	_, settlement := settleForAmend(t, h, admin, player)
	path := fmt.Sprintf("/api/admin/transactions/%s/amend", settlement.TransactionID)
	before := readMoneyState(t)
	valid := fmt.Sprintf(`{"settlement":{"extra_rate_cents":2900},"reason":"wrong rate","request_id":%q}`, uuid.NewString())

	for name, body := range map[string]string{
		"empty body":    ``,
		"broken JSON":   `{"reason":"wrong rate"`,
		"wrong type":    `{"reason":42}`,
		"trailing JSON": valid + `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := h.as(admin).postRaw(path, body).expect(http.StatusBadRequest).ledgerError(); got.Code != "bad_request" {
				t.Errorf("code = %q, want bad_request", got.Code)
			}
			if after := readMoneyState(t); after != before {
				t.Errorf("rejected amend changed money: before %+v, after %+v", before, after)
			}
		})
	}
	h.as(admin).postRaw(path+"/preview", valid+`{}`).expect(http.StatusBadRequest)
}
