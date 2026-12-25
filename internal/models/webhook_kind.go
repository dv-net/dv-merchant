package models

type WebhookKind string //	@name	WebhookKind

const (
	WebhookKindTransfer       WebhookKind = "transfer"
	WebhookKindDeposit        WebhookKind = "deposit"
	WebhookKindTransferStatus WebhookKind = "transfer_status"
	// WebhookKindBalanceChange is a change of the native balance of a hot wallet that is not a
	// deposit. Stores do not get it.
	WebhookKindBalanceChange WebhookKind = "balance_change"
)
