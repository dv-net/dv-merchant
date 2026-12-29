package refund

import (
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/processing"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_blocked_transactions"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
)

type CreateRefundDTO struct {
	WalletID             uuid.UUID `json:"wallet_id"`
	BlockedTransactionID uuid.UUID `json:"blocked_transaction_id"`
	DestinationAddress   string    `json:"destination_address"`
	Email                string    `json:"email"`
} //	@name	CreateRefundDTO

// ToSenderDTO is a refund requested without the email verification,
// the destination address must be one of the deposit senders
type ToSenderDTO struct {
	WalletID             uuid.UUID
	BlockedTransactionID uuid.UUID
	DestinationAddress   string
}

// StoreRefundDTO is a refund requested by the store through the external api.
// Code confirms a refund to an address which is not a deposit sender
type StoreRefundDTO struct {
	StoreID              uuid.UUID
	BlockedTransactionID uuid.UUID
	DestinationAddress   string
	Code                 string
}

type EstimateRefundDTO struct {
	WalletID             uuid.UUID
	BlockedTransactionID uuid.UUID
	DestinationAddress   string
}

type EstimateDTO struct {
	BlockedTransactionID uuid.UUID
	// FromAddress is the deposit address the refund is sent from, it pays the network fee
	FromAddress        string
	DestinationAddress string
	Amount             decimal.Decimal
	CurrencyID         string
	EstimatedFee       decimal.NullDecimal
	FeeCurrencyID      string
	FeeFromAmount      bool
	AmountToReceive    decimal.NullDecimal
	FeeCovered         bool
	FeeBalance         decimal.NullDecimal
	FeeShortage        decimal.NullDecimal
	// EstimatedFeeUSD is EstimatedFee in USD at the store rate. Invalid when the fee is not estimated or a non-zero fee has no rate
	EstimatedFeeUSD decimal.NullDecimal
	// FeeShortageUSD is FeeShortage (fee minus the fee balance) in USD at the same rate. Invalid when the shortage is not reported or a non-zero shortage has no rate
	FeeShortageUSD     decimal.NullDecimal
	ActivationRequired bool
	// ToSender - the destination is the sender of the deposit
	ToSender bool
	// RequiresReview - the refund is sent only after the store owner approves it
	RequiresReview bool
}

type claimCheck struct {
	btx                *models.BlockedTransaction
	tx                 *models.Transaction
	result             *processing.CheckRefundResult
	destinationAddress string
}

type RejectRefundDTO struct {
	RefundRequestID uuid.UUID
	UserID          uuid.UUID
}

type ExecuteRefundNowDTO struct {
	RefundRequestID uuid.UUID
	UserID          uuid.UUID
	TOTP            string
}

type CancelRefundDTO struct {
	RefundRequestID uuid.UUID
	UserID          uuid.UUID
}

type ApproveRefundDTO struct {
	RefundRequestID uuid.UUID
	UserID          uuid.UUID
	TOTP            string
}

const CabinetBucketAvailable = "available"

type CabinetItem struct {
	BlockedTransactionID uuid.UUID
	TransactionID        uuid.UUID
	TxHash               string
	Blockchain           models.Blockchain
	CurrencyID           string
	CurrencyCode         string
	Amount               decimal.Decimal
	AmountUsd            decimal.NullDecimal
	FromAddress          string
	ToAddress            string
	RiskLevel            string
	Score                decimal.Decimal
	BlockReasons         models.AmlBlockReasons
	CreatedAt            pgtype.Timestamp
	RefundStatus         *string
	DestinationAddress   *string
	// RefundExecuteAfter is the time a refund to the deposit sender is sent after the cooldown
	RefundExecuteAfter        pgtype.Timestamp
	RefundToSenderWithoutAuth bool
}

// buildCabinet groups a wallet's blocked transactions by refund status. blocked rows
// already carry their underlying transaction/currency details via the enriching JOIN
// in GetAllByWalletID.
func buildCabinet(
	blocked []*repo_blocked_transactions.GetAllWithTxByWalletIDRow,
	refunds []*models.RefundRequest,
) map[string][]*CabinetItem {
	refundByBlockedTx := make(map[uuid.UUID]*models.RefundRequest, len(refunds))
	for _, r := range refunds {
		refundByBlockedTx[r.BlockedTransactionID] = r
	}

	grouped := make(map[string][]*CabinetItem)
	for _, b := range blocked {
		item := &CabinetItem{
			BlockedTransactionID: b.ID,
			TransactionID:        b.TransactionID,
			TxHash:               b.TxHash,
			Blockchain:           b.Blockchain,
			CurrencyID:           b.CurrencyID,
			CurrencyCode:         b.CurrencyCode,
			Amount:               b.Amount,
			AmountUsd:            b.AmountUsd,
			FromAddress:          b.FromAddress,
			ToAddress:            b.ToAddress,
			RiskLevel:            b.RiskLevel,
			Score:                b.Score,
			BlockReasons:         b.BlockReasons,
			CreatedAt:            b.CreatedAt,
		}

		bucket := CabinetBucketAvailable
		if r, ok := refundByBlockedTx[b.ID]; ok {
			item.RefundStatus = &r.Status
			item.DestinationAddress = &r.DestinationAddress
			item.RefundExecuteAfter = r.ExecuteAfter
			bucket = r.Status
		}
		grouped[bucket] = append(grouped[bucket], item)
	}
	return grouped
}

type RequestWithTxDTO struct {
	models.RefundRequest
	TransactionID uuid.UUID           `json:"transaction_id"`
	TxHash        string              `json:"tx_hash"`
	Amount        decimal.Decimal     `json:"amount"`
	AmountUsd     decimal.NullDecimal `json:"amount_usd"`
	CurrencyID    string              `json:"currency_id"`
	CurrencyCode  string              `json:"currency_code"`
	Blockchain    models.Blockchain   `json:"blockchain"`
	FromAddress   string              `json:"from_address"`
	ToAddress     string              `json:"to_address"`
	RiskLevel     string              `json:"risk_level"`
	Score         decimal.Decimal     `json:"score"`
	// BlockReasons are the "reject" rules which blocked the deposit
	BlockReasons models.AmlBlockReasons `json:"block_reasons"`
} //	@name	RefundRequestWithTx
