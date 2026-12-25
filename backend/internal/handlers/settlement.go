package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/middleware"
	"github.com/weekday-masters/backend/internal/services"
	"github.com/weekday-masters/backend/internal/utils"
)

type SettlementHandler struct {
	settlementService *services.SettlementService
}

func NewSettlementHandler(settlementService *services.SettlementService) *SettlementHandler {
	return &SettlementHandler{settlementService: settlementService}
}

// settlementRequest is the settlement form's state.
//
// Rates are pointers so that "not supplied" is distinguishable from "zero" — the
// common case is submitting only the participant list and letting club settings
// fill in the rest, and an admin setting the extra hours to zero explicitly is a
// different statement from omitting them.
type settlementRequest struct {
	PerHour         bool     `json:"per_hour"`
	ActualShuttles  *int     `json:"actual_shuttles"`
	ExpectedPreview string   `json:"expected_preview"`
	BaseHours       *float64 `json:"base_hours"`
	BaseRateCents   *int64   `json:"base_rate_cents"`
	ExtraHours      *float64 `json:"extra_hours"`
	ExtraRateCents  *int64   `json:"extra_rate_cents"`
	ShuttlesPerHour *float64 `json:"shuttles_per_hour"`
	Lines           []struct {
		HoursPlayed []int  `json:"hours_played"`
		UserID      string `json:"user_id"`
		GuestName   string `json:"guest_name"`
		InBase      bool   `json:"in_base"`
		InExtra     bool   `json:"in_extra"`
		Comped      bool   `json:"comped"`
	} `json:"lines"`
}

// maxSettlementBody bounds the settlement routes. A full roster of lines is a
// few kilobytes.
const maxSettlementBody = 64 << 10

// settlementBody is the body rule for the settlement routes. Unknown fields
// stay accepted: the reversal form sends a request_id this route does not read,
// and an installed copy of the web app may be older than the server.
func settlementBody(allowEmpty bool) jsonBodyRule {
	return jsonBodyRule{limit: maxSettlementBody, allowEmpty: allowEmpty, allowUnknownFields: true}
}

// isPreviewFingerprint reports whether s has the shape of a preview
// fingerprint: 64 lowercase hex characters. Whether it is the current one is
// for the service to decide, under the session lock.
func isPreviewFingerprint(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (r settlementRequest) toInput(sessionID, settledBy uuid.UUID) (services.SettleInput, error) {
	in := services.SettleInput{
		PerHour:         r.PerHour,
		SessionID:       sessionID,
		ActualShuttles:  r.ActualShuttles,
		ExpectedPreview: r.ExpectedPreview,
		BaseHours:       r.BaseHours,
		BaseRateCents:   r.BaseRateCents,
		ExtraHours:      r.ExtraHours,
		ExtraRateCents:  r.ExtraRateCents,
		ShuttlesPerHour: r.ShuttlesPerHour,
		SettledBy:       settledBy,
	}

	// A nil line list means "use the default": everyone who said they were
	// coming. An empty list is a different thing and stays empty.
	if r.Lines == nil {
		return in, nil
	}

	lines := make([]services.LineInput, 0, len(r.Lines))
	for _, line := range r.Lines {
		userID, err := uuid.Parse(line.UserID)
		if err != nil {
			return services.SettleInput{}, err
		}
		lines = append(lines, services.LineInput{
			HoursPlayed: line.HoursPlayed,
			UserID:      userID,
			GuestName:   line.GuestName,
			InBase:      line.InBase,
			InExtra:     line.InExtra,
			Comped:      line.Comped,
		})
	}
	in.Lines = lines
	return in, nil
}

// PreviewSettlement costs a settlement without writing anything.
//
// The form calls this on every change, so what the admin is looking at is always
// what pressing settle will post. It also surfaces a shuttle shortfall here,
// before they commit, rather than after.
func (h *SettlementHandler) PreviewSettlement(c *gin.Context) {
	admin, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	sessionID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid session ID"})
		return
	}

	var req settlementRequest
	// The explicit read rule: a preview with no body is valid and returns the
	// default. Anything that is sent must still be one whole JSON value.
	if err := decodeJSONBody(c, &req, settlementBody(true)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid settlement input."})
		return
	}

	input, err := req.toInput(sessionID, admin.ID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid user ID on a line"})
		return
	}

	preview, err := h.settlementService.Preview(input)
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	c.JSON(http.StatusOK, preview)
}

// SettleSession posts the settlement.
func (h *SettlementHandler) SettleSession(c *gin.Context) {
	admin, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	sessionID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid session ID"})
		return
	}

	var req settlementRequest
	if err := decodeJSONBody(c, &req, settlementBody(false)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid settlement input."})
		return
	}
	// Required here, not in SettlementService.Settle: the seed and the amend
	// path call the service with no fingerprint on purpose, and this handler is
	// the only way a request body reaches Settle with one the caller chose.
	if !isPreviewFingerprint(req.ExpectedPreview) {
		c.JSON(http.StatusBadRequest, gin.H{"code": "preview_required", "message": "Review the settlement preview before settling."})
		return
	}

	input, err := req.toInput(sessionID, admin.ID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid user ID on a line"})
		return
	}

	settlement, preview, err := h.settlementService.Settle(input)
	if err != nil {
		respondLedgerError(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"settlement":  settlement,
		"hour_bands":  preview.HourBands,
		"bands":       preview.Bands,
		"totals":      preview.Totals,
		"lines":       preview.Lines,
		"stock_after": preview.StockAfter,
	})
}

type reverseRequest struct {
	Reason      string     `json:"reason"`
	Description string     `json:"description"`
	RequestID   *uuid.UUID `json:"request_id"`
}

// ReverseSettlement unwinds a settled session so it can be settled again.
func (h *SettlementHandler) ReverseSettlement(c *gin.Context) {
	admin, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	settlementID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid settlement ID"})
		return
	}

	var req reverseRequest
	if err := decodeJSONBody(c, &req, settlementBody(false)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid reversal input."})
		return
	}

	reason := req.Reason
	if reason == "" {
		reason = req.Description
	}
	if req.RequestID != nil {
		txn, err := h.settlementService.ReplayableSettlementReversal(settlementID, reason, *req.RequestID, admin)
		if err != nil {
			respondCorrectionError(c, err)
			return
		}
		c.JSON(http.StatusCreated, txn)
		return
	}
	reason, err = services.ValidateCorrectionReason(reason)
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	txn, err := h.settlementService.ReverseSettlement(settlementID, reason, admin.ID)
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, txn)
}

// ListSessionHistory returns past sessions, settled or not.
//
// An unsettled finished session still appears, marked as awaiting settlement,
// rather than being hidden — it is exactly the thing the admin needs to be
// reminded about.
func (h *SettlementHandler) ListSessionHistory(c *gin.Context) {
	limit, offset := parsePaging(c)
	between, err := parsePlayDateRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	items, total, err := h.settlementService.ListPastSessions(limit, offset, between)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total})
}

// parsePlayDateRange reads the optional `from` and `to` history filters. Each is
// a Sydney calendar day as YYYY-MM-DD, both ends inclusive. An empty value means
// no limit on that end.
func parsePlayDateRange(c *gin.Context) (services.PlayDateRange, error) {
	var between services.PlayDateRange
	for name, target := range map[string]**time.Time{"from": &between.From, "to": &between.To} {
		raw := c.Query(name)
		if raw == "" {
			continue
		}
		day, err := utils.ParseDateInSydney(raw)
		if err != nil {
			return services.PlayDateRange{}, fmt.Errorf("Invalid %s date. Use YYYY-MM-DD.", name)
		}
		*target = &day
	}
	if between.From != nil && between.To != nil && between.From.After(*between.To) {
		return services.PlayDateRange{}, errors.New("The from date must not be after the to date.")
	}
	return between, nil
}

// GetSessionSettlement returns the full breakdown of a settled session, readable
// by any approved member so the split can be checked by the people in it.
func (h *SettlementHandler) GetSessionSettlement(c *gin.Context) {
	sessionID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid session ID"})
		return
	}

	settlementID := uuid.Nil
	if raw, provided := c.GetQuery("settlement_id"); provided {
		parsed, parseErr := uuid.Parse(raw)
		if parseErr != nil || parsed == uuid.Nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid settlement ID"})
			return
		}
		settlementID = parsed
	}
	view, err := h.settlementService.SettlementForSessionVersion(sessionID, settlementID)
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	if view == nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_settled", "message": "This session has not been settled yet."})
		return
	}
	c.JSON(http.StatusOK, view)
}
