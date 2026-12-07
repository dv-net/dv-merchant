package converters

import (
	"testing"

	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/goccy/go-json"
	"github.com/stretchr/testify/require"
)

func TestTopUpAddressesEncodeAsEmptyArray(t *testing.T) {
	body, err := json.Marshal(FromTopUpAddressesToResponse(nil))
	require.NoError(t, err)
	require.Equal(t, "[]", string(body))

	filled, err := json.Marshal(FromTopUpAddressesToResponse([]user.TopUpAddress{{
		CurrencyID: "USDT.Tron",
		Blockchain: "tron",
		Address:    "TAddress",
	}}))
	require.NoError(t, err)
	require.JSONEq(t, `[{"currency_id":"USDT.Tron","blockchain":"tron","address":"TAddress"}]`, string(filled))
}
