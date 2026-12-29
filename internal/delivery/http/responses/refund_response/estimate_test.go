package refund_response

import (
	"testing"

	"github.com/dv-net/dv-merchant/internal/service/refund"

	"github.com/goccy/go-json"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefundEstimateResponseFeeUSD(t *testing.T) {
	feeUSD := decimal.RequireFromString("12.34")
	estimate := &refund.EstimateDTO{
		EstimatedFeeUSD: decimal.NewNullDecimal(feeUSD),
	}

	got := NewRefundEstimateResponse(estimate)
	require.True(t, got.EstimatedFeeUSD.Valid)
	assert.True(t, got.EstimatedFeeUSD.Decimal.Equal(feeUSD))
	assert.False(t, got.FeeShortageUSD.Valid)

	external := NewExternalRefundEstimateResponse(estimate)
	require.True(t, external.EstimatedFeeUSD.Valid)
	assert.True(t, external.EstimatedFeeUSD.Decimal.Equal(feeUSD))

	body, err := json.Marshal(got)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(body, &payload))
	assert.Equal(t, "12.34", payload["estimated_fee_usd"])
	assert.Nil(t, payload["fee_shortage_usd"])

	externalBody, err := json.Marshal(external)
	require.NoError(t, err)
	var externalPayload map[string]any
	require.NoError(t, json.Unmarshal(externalBody, &externalPayload))
	assert.Equal(t, "12.34", externalPayload["estimated_fee_usd"])
	assert.Nil(t, externalPayload["fee_shortage_usd"])

	shortageUSD := decimal.RequireFromString("0.50")
	quoted := NewRefundEstimateResponse(&refund.EstimateDTO{
		EstimatedFeeUSD: decimal.NewNullDecimal(feeUSD),
		FeeShortageUSD:  decimal.NewNullDecimal(shortageUSD),
	})
	quotedBody, err := json.Marshal(quoted)
	require.NoError(t, err)
	var quotedPayload map[string]any
	require.NoError(t, json.Unmarshal(quotedBody, &quotedPayload))
	assert.Equal(t, "12.34", quotedPayload["estimated_fee_usd"])
	assert.Equal(t, "0.5", quotedPayload["fee_shortage_usd"])
}

func TestExternalRefundEstimateCodeRequired(t *testing.T) {
	// a refund to the sender may need the approval of the store owner, but never the email code
	got := NewExternalRefundEstimateResponse(&refund.EstimateDTO{ToSender: true, RequiresReview: true})
	assert.False(t, got.CodeRequired)
	assert.True(t, got.RequiresReview)

	got = NewExternalRefundEstimateResponse(&refund.EstimateDTO{RequiresReview: true})
	assert.True(t, got.CodeRequired)
}
