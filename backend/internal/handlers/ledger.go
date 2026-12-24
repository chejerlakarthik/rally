package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/middleware"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services"
	"github.com/weekday-masters/backend/internal/utils"
)

type LedgerHandler struct {
	ledgerService *services.LedgerService
	corrector     *services.TransactionCorrector
}

func NewLedgerHandler(ledgerService *services.LedgerService) *LedgerHandler {
	return &LedgerHandler{ledgerService: ledgerService, corrector: services.NewTransactionCorrector(ledgerService)}
}

// RegisterRoutes binds access checks before handlers in both server and tests.
// protected must already validate identity (AuthMiddleware in the server).
func (h *LedgerHandler) RegisterRoutes(protected *gin.RouterGroup) {
	approved := protected.Group("")
	approved.Use(middleware.RequireApproved())
	approved.GET("/accounts", h.ListBalances)
	approved.GET("/accounts/me", h.GetMyBalance)
	approved.GET("/accounts/me/spend", h.GetMySpend)
	approved.GET("/accounts/me/entries", h.GetMyEntries)
	approved.GET("/accounts/entries", h.GetEntries)
	approved.GET("/accounts/activity", h.GetActivity)
	approved.GET("/position", h.GetPosition)

	admin := protected.Group("/admin")
	admin.Use(middleware.RequireAdmin())
	admin.GET("/asset-purchases", middleware.RequireApproved(), h.ListAssetPurchases)
	admin.POST("/asset-purchases/:id/correct", middleware.RequireApproved(), h.CorrectAssetPurchase)
	admin.POST("/transactions/topup", h.RecordTopup)
	admin.POST("/transactions/withdrawal", h.RecordWithdrawal)
	admin.POST("/transactions/court-credit", h.RecordCourtCredit)
	admin.POST("/balance-corrections", middleware.RequireApproved(), h.CorrectAssetBalance)
	admin.GET("/balance-corrections", middleware.RequireApproved(), h.ListBalanceCorrections)
	admin.POST("/transactions/shuttle-purchase", h.RecordShuttlePurchase)
	admin.POST("/transactions/opening-balances", h.RecordOpeningBalances)
	// Amend and reverse (spec 018): one set of routes for every kind, refused
	// for kinds without a handler.
	admin.GET("/transactions/:id/amend", middleware.RequireApproved(), h.GetAmendSeed)
	admin.POST("/transactions/:id/amend/preview", middleware.RequireApproved(), h.PreviewAmend)
	admin.POST("/transactions/:id/amend", middleware.RequireApproved(), h.AmendTransaction)
	admin.POST("/transactions/:id/reverse", middleware.RequireApproved(), h.ReverseTransaction)
	admin.GET("/position", h.GetPosition) // Compatibility with older clients.
	admin.GET("/position/integrity", h.GetIntegrity)
}

// respondLedgerError translates a domain failure into the structured body the
// frontend keys off. A bare 500 would leave the settlement form unable to tell
// "you are short on shuttles" from "the server fell over".
func respondLedgerError(c *gin.Context, err error) {
	if ledgerErr, ok := services.AsLedgerError(err); ok {
		body := gin.H{"code": ledgerErr.Code, "message": ledgerErr.Message}
		if len(ledgerErr.Details) > 0 {
			body["details"] = ledgerErr.Details
		}
		c.JSON(ledgerErr.Status, body)
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
}

func parsePaging(c *gin.Context) (limit, offset int) {
	limit, _ = strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ = strconv.Atoi(c.DefaultQuery("offset", "0"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// --- reads (approved members) ---------------------------------------------

// ListBalances returns every member's balance. Visible to all approved members:
// the club already worked this way in Splitwise and is comfortable with it.
func (h *LedgerHandler) ListBalances(c *gin.Context) {
	balances, err := h.ledgerService.AllPlayerBalances()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": balances})
}

// GetMyBalance backs the header chip, so it is deliberately tiny — it is
// requested on nearly every screen.
func (h *LedgerHandler) GetMyBalance(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	balance, err := h.ledgerService.BalanceOfUser(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}

	threshold, err := lowBalanceThreshold()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}

	// The threshold rule lives here rather than in the frontend so there is one
	// definition of "running low" rather than two that can drift.
	state := "ok"
	switch {
	case balance < 0:
		state = "negative"
	case balance < threshold:
		state = "low"
	}

	c.JSON(http.StatusOK, gin.H{"balance_cents": balance, "state": state})
}

// GetMySpend never accepts a caller-selected member or club-wide scope.
func (h *LedgerHandler) GetMySpend(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}
	spend, err := h.ledgerService.MySpend(user.ID, utils.NowInSydney())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "Could not load your spend"})
		return
	}
	c.JSON(http.StatusOK, spend)
}

// GetMyEntries returns the caller's own itemised history.
func (h *LedgerHandler) GetMyEntries(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	limit, offset := parsePaging(c)
	entries, total, err := h.ledgerService.MyEntries(user.ID, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": entries, "total": total})
}

// GetEntries shares member movements, but never accepts a caller-selected user
// ID for the default personal view. Membership is checked by the route group.
func (h *LedgerHandler) GetEntries(c *gin.Context) {
	h.getHistory(c, false)
}

func (h *LedgerHandler) GetActivity(c *gin.Context) {
	h.getHistory(c, true)
}

func (h *LedgerHandler) getHistory(c *gin.Context, groupGames bool) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}
	limit, offset := parsePaging(c)
	filter := services.LedgerHistoryFilter{UserID: &user.ID, Limit: limit, Offset: offset}
	switch c.DefaultQuery("scope", "mine") {
	case "mine":
	case "all":
		filter.UserID = nil
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope must be mine or all"})
		return
	}
	switch filter.Type = c.DefaultQuery("type", "all"); filter.Type {
	case "all", "session", "topup", "shared_expense":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "type must be all, session, topup or shared_expense"})
		return
	}
	var items interface{}
	var total int64
	if groupGames {
		items, total, err = h.ledgerService.Activity(filter)
	} else {
		items, total, err = h.ledgerService.Entries(filter)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total})
}

// --- writes (admin only) --------------------------------------------------

// request_id is the submission key on the four create routes. The client mints
// one per submission and resends it on a retry, so a reply lost after the write
// committed cannot become a second transaction. It is parsed by hand rather than
// with a binding tag so that a missing key reads the same as a malformed one.
type cashRequest struct {
	RequestID   string `json:"request_id"`
	UserID      string `json:"user_id" binding:"required"`
	AmountCents int64  `json:"amount_cents" binding:"required"`
	OccurredAt  string `json:"occurred_at"`
	Description string `json:"description"`
}

func (h *LedgerHandler) RecordTopup(c *gin.Context)      { h.recordCash(c, true) }
func (h *LedgerHandler) RecordWithdrawal(c *gin.Context) { h.recordCash(c, false) }

func (h *LedgerHandler) recordCash(c *gin.Context, isTopup bool) {
	admin, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	var req cashRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	requestID, ok := parseRequestID(c, req.RequestID)
	if !ok {
		return
	}

	userID, err := uuid.Parse(req.UserID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid user ID"})
		return
	}

	occurredAt, err := parseSubmittedOccurredAt(req.OccurredAt)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	input := services.CashInput{
		RequestID:   requestID,
		UserID:      userID,
		AmountCents: req.AmountCents,
		OccurredAt:  occurredAt,
		Description: req.Description,
		CreatedBy:   admin.ID,
	}

	var txn *models.Transaction
	if isTopup {
		txn, err = h.ledgerService.RecordTopup(input)
	} else {
		txn, err = h.ledgerService.RecordWithdrawal(input)
	}
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, txn)
}

type assetPurchaseRequest struct {
	RequestID   string `json:"request_id"`
	AmountCents int64  `json:"amount_cents" binding:"required"`
	Units       int    `json:"units"`
	OccurredAt  string `json:"occurred_at"`
	Description string `json:"description"`
}

func (h *LedgerHandler) RecordCourtCredit(c *gin.Context) {
	h.recordAsset(c, func(in services.AssetPurchaseInput) (*models.Transaction, error) {
		return h.ledgerService.RecordCourtCreditPurchase(in)
	})
}

func (h *LedgerHandler) RecordShuttlePurchase(c *gin.Context) {
	h.recordAsset(c, func(in services.AssetPurchaseInput) (*models.Transaction, error) {
		return h.ledgerService.RecordShuttlePurchase(in)
	})
}

func (h *LedgerHandler) recordAsset(c *gin.Context, record func(services.AssetPurchaseInput) (*models.Transaction, error)) {
	admin, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	var req assetPurchaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	requestID, ok := parseRequestID(c, req.RequestID)
	if !ok {
		return
	}

	occurredAt, err := parseSubmittedOccurredAt(req.OccurredAt)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	txn, err := record(services.AssetPurchaseInput{
		RequestID:   requestID,
		AmountCents: req.AmountCents,
		Units:       req.Units,
		OccurredAt:  occurredAt,
		Description: req.Description,
		CreatedBy:   admin.ID,
	})
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, txn)
}

type openingBalancesRequest struct {
	OccurredAt string `json:"occurred_at"`
	Players    []struct {
		UserID       string `json:"user_id"`
		BalanceCents int64  `json:"balance_cents"`
	} `json:"players"`
	BankCents        int64 `json:"bank_cents"`
	CourtCreditCents int64 `json:"court_credit_cents"`
	ShuttleStock     struct {
		Units       int   `json:"units"`
		AmountCents int64 `json:"amount_cents"`
	} `json:"shuttle_stock"`
}

func (h *LedgerHandler) RecordOpeningBalances(c *gin.Context) {
	admin, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": err.Error()})
		return
	}

	var req openingBalancesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	occurredAt, err := parseOccurredAt(req.OccurredAt)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": err.Error()})
		return
	}

	players := make([]services.OpeningPlayerBalance, 0, len(req.Players))
	for _, p := range req.Players {
		userID, err := uuid.Parse(p.UserID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid user ID: " + p.UserID})
			return
		}
		players = append(players, services.OpeningPlayerBalance{UserID: userID, BalanceCents: p.BalanceCents})
	}

	txn, err := h.ledgerService.RecordOpeningBalances(services.OpeningBalancesInput{
		Players:          players,
		BankCents:        req.BankCents,
		CourtCreditCents: req.CourtCreditCents,
		ShuttleUnits:     req.ShuttleStock.Units,
		ShuttleCents:     req.ShuttleStock.AmountCents,
		OccurredAt:       occurredAt,
		CreatedBy:        admin.ID,
	})
	if err != nil {
		respondLedgerError(c, err)
		return
	}
	c.JSON(http.StatusCreated, txn)
}

// reverseRequest is the body of the settlement reversal route. Older clients
// sent the reason as description; it is still accepted there.
type reverseRequest struct {
	Reason      string `json:"reason"`
	Description string `json:"description"`
}

// --- helpers --------------------------------------------------------------

// parseOccurredAt accepts an RFC3339 timestamp, defaulting to now in Sydney.
// Money often gets recorded days after it moved, and the ledger should read in
// the order things actually happened.
func parseOccurredAt(value string) (time.Time, error) {
	if value == "" {
		return utils.NowInSydney(), nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, errors.New("occurred_at must be an RFC3339 timestamp")
	}
	return parsed.In(utils.SydneyLocation), nil
}

// parseSubmittedOccurredAt leaves an omitted date as the zero time instead of
// resolving it to now. The ledger still records now, but the submission key is
// bound to what the admin sent, and "now" differs between a request and its
// retry.
func parseSubmittedOccurredAt(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return parseOccurredAt(value)
}

// parseRequestID reads a create route's submission key, writing the refusal
// itself when there is none.
func parseRequestID(c *gin.Context, value string) (uuid.UUID, bool) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_input", "message": "Provide a submission ID."})
		return uuid.Nil, false
	}
	return id, true
}

func lowBalanceThreshold() (int64, error) {
	return models.NotificationBalanceThresholdCents, nil
}

// --- club position (admin only) -------------------------------------------

// GetPosition answers whether the club is square with its players.
func (h *LedgerHandler) GetPosition(c *gin.Context) {
	position, err := h.ledgerService.Position()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, position)
}

// GetIntegrity recomputes the invariant from the entries themselves, so it can
// be checked independently of the code that maintains it.
func (h *LedgerHandler) GetIntegrity(c *gin.Context) {
	report, err := h.ledgerService.Integrity()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, report)
}
