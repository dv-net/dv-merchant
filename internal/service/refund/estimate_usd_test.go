package refund

import (
	"context"
	"errors"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/currconv"
	"github.com/dv-net/dv-merchant/internal/service/processing"
	"github.com/dv-net/dv-merchant/internal/service/setting"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingConvertor struct {
	calls  []currconv.ConvertDTO
	rate   decimal.Decimal
	err    error
	failOn int // 0 fails every call when err is set; n fails only the nth call
}

func (c *recordingConvertor) Convert(_ context.Context, dto currconv.ConvertDTO) (decimal.Decimal, error) {
	c.calls = append(c.calls, dto)
	if c.err != nil && (c.failOn == 0 || len(c.calls) == c.failOn) {
		return decimal.Decimal{}, c.err
	}
	amount, err := decimal.NewFromString(dto.Amount)
	if err != nil {
		return decimal.Decimal{}, err
	}
	return amount.Mul(c.rate), nil
}

func TestEstimateRefundToSenderFeeUSD(t *testing.T) {
	ctx := context.Background()
	fee := "0.000051059069142369"
	shortage := decimal.RequireFromString("0.0000403478090611078")
	scale := decimal.RequireFromString("1.5")
	rate := decimal.NewFromInt(3000)

	newQuoted := func() (*toSenderFixture, *recordingConvertor) {
		f := newToSenderFixture(strPtr(setting.RefundAuthModeCustomAddressOnly), true)
		f.executor.result = &processing.CheckRefundResult{
			EstimatedFee: &fee,
			FeeShortage:  decimal.NewNullDecimal(shortage),
			FeeBalance:   decimal.NewNullDecimal(decimal.Zero),
		}
		f.storage.stores = &fakeStores{store: &models.Store{
			ID:         f.btx.StoreID,
			RateSource: models.RateSourceBinance,
			RateScale:  scale,
		}}
		// the deposit is a stablecoin; the network fee is the native coin
		f.tx.CurrencyID = "USDT.Ethereum"
		f.storage.currencies = &fakeCurrencies{byID: map[string]*models.Currency{
			"ETH.Ethereum":  {ID: "ETH.Ethereum", Code: "ETH", IsStablecoin: false},
			"USDT.Ethereum": {ID: "USDT.Ethereum", Code: "USDT", IsStablecoin: true},
		}}
		conv := &recordingConvertor{rate: rate}
		f.svc.currConv = conv
		return f, conv
	}

	t.Run("native fee and shortage are quoted in usd", func(t *testing.T) {
		f, conv := newQuoted()

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)

		require.True(t, res.EstimatedFee.Valid)
		assert.Equal(t, fee, res.EstimatedFee.Decimal.String())
		require.True(t, res.EstimatedFeeUSD.Valid)
		assert.True(t, res.EstimatedFeeUSD.Decimal.Equal(decimal.RequireFromString(fee).Mul(rate)))
		require.True(t, res.FeeShortageUSD.Valid)
		assert.True(t, res.FeeShortageUSD.Decimal.Equal(shortage.Mul(rate)))
		assert.True(t, res.AmountToReceive.Decimal.Equal(res.Amount), "a token refund does not subtract the network fee")

		require.Len(t, conv.calls, 2)
		for _, call := range conv.calls {
			assert.Equal(t, models.RateSourceBinance.String(), call.Source)
			assert.Equal(t, "ETH", call.From)
			assert.Equal(t, models.CurrencyCodeUSDT, call.To)
			assert.False(t, call.StableCoin)
			require.NotNil(t, call.Scale)
			assert.True(t, call.Scale.Equal(scale))
		}
		assert.Equal(t, fee, conv.calls[0].Amount)
		assert.Equal(t, shortage.String(), conv.calls[1].Amount)
		assert.Equal(t, "ETH.Ethereum", f.storage.currencies.gotID)
	})

	t.Run("stablecoin flag is taken from the fee currency", func(t *testing.T) {
		f, conv := newQuoted()
		f.storage.currencies.byID["ETH.Ethereum"].IsStablecoin = true

		_, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		require.NotEmpty(t, conv.calls)
		assert.Equal(t, "ETH", conv.calls[0].From)
		assert.True(t, conv.calls[0].StableCoin)
		assert.Equal(t, "ETH.Ethereum", f.storage.currencies.gotID)
	})

	t.Run("fee taken from the amount is quoted and not returned to the payer", func(t *testing.T) {
		f, conv := newQuoted()
		f.executor.result.FeeFromAmount = true
		f.executor.result.FeeShortage = decimal.NullDecimal{}

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		assert.True(t, res.AmountToReceive.Decimal.Equal(res.Amount.Sub(res.EstimatedFee.Decimal)))
		require.True(t, res.EstimatedFeeUSD.Valid)
		assert.True(t, res.EstimatedFeeUSD.Decimal.Equal(decimal.RequireFromString(fee).Mul(rate)))
		assert.False(t, res.FeeShortageUSD.Valid)
		require.Len(t, conv.calls, 1)
		assert.Equal(t, fee, conv.calls[0].Amount)
	})

	t.Run("missing rate leaves the native amounts and null usd", func(t *testing.T) {
		f, conv := newQuoted()
		conv.err = errors.New("rate missing")

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		assert.True(t, res.EstimatedFee.Valid)
		assert.True(t, res.FeeShortage.Valid)
		assert.False(t, res.EstimatedFeeUSD.Valid)
		assert.False(t, res.FeeShortageUSD.Valid)
		assert.Len(t, conv.calls, 1)
	})

	t.Run("a missing shortage rate keeps the fee quote", func(t *testing.T) {
		f, conv := newQuoted()
		conv.err = errors.New("rate missing")
		conv.failOn = 2

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		require.True(t, res.EstimatedFeeUSD.Valid)
		assert.True(t, res.EstimatedFeeUSD.Decimal.Equal(decimal.RequireFromString(fee).Mul(rate)))
		assert.True(t, res.FeeShortage.Valid)
		assert.False(t, res.FeeShortageUSD.Valid)
		assert.Len(t, conv.calls, 2)
		assert.Equal(t, shortage.String(), conv.calls[1].Amount)
	})

	t.Run("fee is not estimated", func(t *testing.T) {
		f, conv := newQuoted()
		f.executor.result = &processing.CheckRefundResult{FeeFromAmount: true}

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		assert.False(t, res.EstimatedFee.Valid)
		assert.False(t, res.EstimatedFeeUSD.Valid)
		assert.False(t, res.FeeShortageUSD.Valid)
		assert.Empty(t, conv.calls)
	})

	t.Run("zero fee is zero usd without a rate", func(t *testing.T) {
		f, conv := newQuoted()
		zero := "0"
		f.executor.result = &processing.CheckRefundResult{EstimatedFee: &zero}
		conv.err = errors.New("rate missing")

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		require.True(t, res.EstimatedFeeUSD.Valid)
		assert.True(t, res.EstimatedFeeUSD.Decimal.IsZero())
		assert.False(t, res.FeeShortageUSD.Valid)
		assert.Empty(t, conv.calls)
	})

	t.Run("zero shortage is zero usd when the fee rate is missing", func(t *testing.T) {
		f, conv := newQuoted()
		f.executor.result.FeeShortage = decimal.NewNullDecimal(decimal.Zero)
		conv.err = errors.New("rate missing")

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		assert.False(t, res.EstimatedFeeUSD.Valid)
		require.True(t, res.FeeShortage.Valid)
		assert.True(t, res.FeeShortage.Decimal.IsZero())
		require.True(t, res.FeeShortageUSD.Valid)
		assert.True(t, res.FeeShortageUSD.Decimal.IsZero())
		assert.Len(t, conv.calls, 1)
		assert.Equal(t, fee, conv.calls[0].Amount)
	})

	t.Run("store rate is not loaded", func(t *testing.T) {
		f, conv := newQuoted()
		f.storage.stores.err = pgx.ErrNoRows

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		assert.True(t, res.EstimatedFee.Valid)
		assert.True(t, res.FeeShortage.Valid)
		assert.False(t, res.EstimatedFeeUSD.Valid)
		assert.False(t, res.FeeShortageUSD.Valid)
		assert.Empty(t, conv.calls)
	})

	t.Run("fee currency is not loaded", func(t *testing.T) {
		f, conv := newQuoted()
		f.storage.currencies.err = pgx.ErrNoRows

		res, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.NoError(t, err)
		assert.True(t, res.EstimatedFee.Valid)
		assert.False(t, res.EstimatedFeeUSD.Valid)
		assert.False(t, res.FeeShortageUSD.Valid)
		assert.Empty(t, conv.calls)
	})

	t.Run("store lookup failure fails the estimate", func(t *testing.T) {
		f, _ := newQuoted()
		dbErr := errors.New("db down")
		f.storage.stores.err = dbErr

		_, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.ErrorIs(t, err, dbErr)
	})

	t.Run("fee currency lookup failure fails the estimate", func(t *testing.T) {
		f, _ := newQuoted()
		dbErr := errors.New("db down")
		f.storage.currencies.err = dbErr

		_, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.ErrorIs(t, err, dbErr)
	})

	t.Run("canceled request is not a missing rate", func(t *testing.T) {
		f, conv := newQuoted()
		conv.err = context.Canceled

		_, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("missing convertor fails the estimate", func(t *testing.T) {
		f, _ := newQuoted()
		f.svc.currConv = nil

		_, err := f.svc.EstimateRefundToSender(ctx, f.dto())
		require.Error(t, err)
	})
}
