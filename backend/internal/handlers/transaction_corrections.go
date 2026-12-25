package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/middleware"
	"github.com/weekday-masters/backend/internal/services"
	"gorm.io/gorm"
)

const maxAmendBody = 64 << 10

func transactionParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Invalid transaction ID"})
		return uuid.Nil, false
	}
	return id, true
}

func respondCorrectionError(c *gin.Context, err error) {
	if _, ok := services.AsLedgerError(err); ok {
		respondLedgerError(c, err)
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "Transaction not found."})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "Could not change the transaction. Try again."})
}

// decodeAmendRequest reads one bounded JSON value. Unknown fields are ignored,
// so a form can send its usual request shape (for example expected_preview)
// unchanged. Only a preview may arrive with no body: a write must say what it
// changes.
func decodeAmendRequest(c *gin.Context, target any, allowEmpty bool) bool {
	rule := jsonBodyRule{limit: maxAmendBody, allowEmpty: allowEmpty, allowUnknownFields: true}
	if err := decodeJSONBody(c, target, rule); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "Check the request fields and try again."})
		return false
	}
	return true
}

// GetAmendSeed returns the amend form's starting values: the version's recorded
// inputs, never current club defaults.
func (h *LedgerHandler) GetAmendSeed(c *gin.Context) {
	id, ok := transactionParam(c)
	if !ok {
		return
	}
	seed, err := h.corrector.Seed(id)
	if err != nil {
		respondCorrectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, seed)
}

// PreviewAmend costs an amend without writing anything.
func (h *LedgerHandler) PreviewAmend(c *gin.Context) {
	actor, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "Sign in to continue."})
		return
	}
	id, ok := transactionParam(c)
	if !ok {
		return
	}
	var req services.AmendRequest
	if !decodeAmendRequest(c, &req, true) {
		return
	}
	preview, err := h.corrector.Preview(id, req, actor)
	if err != nil {
		respondCorrectionError(c, err)
		return
	}
	c.JSON(http.StatusOK, preview)
}

// AmendTransaction reverses the version and posts its replacement in one step.
func (h *LedgerHandler) AmendTransaction(c *gin.Context) {
	actor, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "Sign in to continue."})
		return
	}
	id, ok := transactionParam(c)
	if !ok {
		return
	}
	var req services.AmendRequest
	if !decodeAmendRequest(c, &req, false) {
		return
	}
	result, err := h.corrector.Amend(id, req, actor)
	if err != nil {
		respondCorrectionError(c, err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

type reverseTransactionRequest struct {
	Reason              string    `json:"reason"`
	RequestID           uuid.UUID `json:"request_id"`
	ExpectedFingerprint string    `json:"expected_fingerprint,omitempty"`
}

// ReverseTransaction undoes a settlement or shared expense with its exact
// inverse. There is deliberately no edit or delete endpoint: corrections are
// new transactions.
func (h *LedgerHandler) ReverseTransaction(c *gin.Context) {
	actor, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "Sign in to continue."})
		return
	}
	id, ok := transactionParam(c)
	if !ok {
		return
	}
	var req reverseTransactionRequest
	if !decodeAmendRequest(c, &req, false) {
		return
	}
	reversal, err := h.corrector.Reverse(id, req.Reason, req.RequestID, actor, req.ExpectedFingerprint)
	if err != nil {
		respondCorrectionError(c, err)
		return
	}
	c.JSON(http.StatusCreated, reversal)
}
