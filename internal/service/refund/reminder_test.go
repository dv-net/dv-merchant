package refund

import (
	"net/url"
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/internal/constants"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_blocked_transactions"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewReminderPayload(t *testing.T) {
	row := &repo_blocked_transactions.ClaimRefundRemindersRow{
		ID:           uuid.New(),
		WalletID:     uuid.New(),
		RiskLevel:    "high",
		BlockReasons: models.AmlBlockReasons{{RiskType: constants.AmlRiskTypeTotalScore, Value: decimal.NewFromInt(87)}},
		TxHash:       "0xabc",
		AmountUsd:    decimal.NewNullDecimal(decimal.RequireFromString("34.129")),
		PaymentDate:  pgtype.Timestamp{Time: time.Date(2026, 12, 15, 14, 32, 0, 0, time.UTC), Valid: true},
		CurrencyCode: "USDT",
		Blockchain:   models.BlockchainTron,
		Email:        pgtype.Text{String: "payer@example.com", Valid: true},
		Locale:       "ru",
		DaysLeft:     84,
	}

	payFormURL, err := url.Parse("https://pay.example.com/")
	require.NoError(t, err)

	data := newReminderPayload(row, payFormURL, 90)
	assert.Equal(t, "https://pay.example.com/pay/wallet/"+row.WalletID.String(), data.RefundURL)
	assert.Equal(t, "$34.12", data.UsdAmount)
	assert.Equal(t, "tron", data.Blockchain)
	assert.Equal(t, "2026-12-15 14:32:00", data.PaymentDate)
	assert.Equal(t, "90", data.StorageDays)
	assert.Equal(t, "84", data.DaysLeft)
	require.Len(t, data.BlockReasons, 1)
	assert.Equal(t, "87", data.BlockReasons[0].Value)

	assert.Empty(t, newReminderPayload(row, nil, 90).RefundURL, "no link without the payment form domain")
}
