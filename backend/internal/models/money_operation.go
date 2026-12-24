package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// MoneyOperationAction identifies a keyed money submission. It is separate from
// TransactionKind: a correction appends two transactions. The record_* actions
// are plain creates with no review step; they are keyed so that a retry after a
// lost reply returns the original transaction instead of posting a second one.
type MoneyOperationAction string

const (
	MoneyOperationCorrectTopup         MoneyOperationAction = "correct_topup"
	MoneyOperationReverseTransaction   MoneyOperationAction = "reverse_transaction"
	MoneyOperationCreateSharedExpense  MoneyOperationAction = "create_shared_expense"
	MoneyOperationCorrectSharedExpense MoneyOperationAction = "correct_shared_expense"
	MoneyOperationCorrectSettlement    MoneyOperationAction = "correct_settlement"

	MoneyOperationRecordTopup               MoneyOperationAction = "record_topup"
	MoneyOperationRecordWithdrawal          MoneyOperationAction = "record_withdrawal"
	MoneyOperationRecordCourtCreditPurchase MoneyOperationAction = "record_court_credit_purchase"
	MoneyOperationRecordShuttlePurchase     MoneyOperationAction = "record_shuttle_purchase"

	// MoneyOperationAmendTransaction replaces a session settlement or shared
	// expense with a corrected version: an exact reversal (step 0) and the
	// replacement (step 1), posted together (spec 018).
	MoneyOperationAmendTransaction MoneyOperationAction = "amend_transaction"
)

// IsUnreviewedCreate reports whether the action is a direct create: no target
// transaction, no preview fingerprint, and no reason.
func (a MoneyOperationAction) IsUnreviewedCreate() bool {
	switch a {
	case MoneyOperationRecordTopup, MoneyOperationRecordWithdrawal,
		MoneyOperationRecordCourtCreditPurchase, MoneyOperationRecordShuttlePurchase:
		return true
	}
	return false
}

// MoneyOperation durably binds one submission ID to its accepted contents and
// response. A reservation and its completed response share the caller's DB
// transaction; an incomplete reservation cannot commit. Completed rows cannot
// be changed or deleted. Payloads are internal, not a public read API.
type MoneyOperation struct {
	ID                  uuid.UUID            `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	ActorID             uuid.UUID            `gorm:"type:uuid;not null" json:"-"`
	Action              MoneyOperationAction `gorm:"type:text;not null" json:"-"`
	TargetTransactionID *uuid.UUID           `gorm:"type:uuid" json:"-"`
	PayloadHash         string               `gorm:"type:char(64);not null" json:"-"`
	CanonicalPayload    string               `gorm:"type:jsonb;not null" json:"-"`
	ResponseStatus      *int16               `gorm:"type:smallint" json:"-"`
	ResponseBody        *string              `gorm:"type:jsonb" json:"-"`
	CreatedAt           time.Time            `gorm:"not null;default:clock_timestamp()" json:"created_at"`
	Sequence            int64                `gorm:"->;not null;default:nextval('money_operations_sequence')" json:"-"`
}

func (o *MoneyOperation) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}
