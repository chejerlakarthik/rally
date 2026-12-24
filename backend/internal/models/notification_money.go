package models

const (
	NotificationSessionCharge         NotificationType = "session_charge"
	NotificationSessionChargeReversed NotificationType = "session_charge_reversed"
	NotificationSharedExpense         NotificationType = "shared_expense"
	// NotificationTransactionAmended tells a member their share of an amended
	// session settlement or shared expense changed (spec 018).
	NotificationTransactionAmended NotificationType = "transaction_amended"
)
