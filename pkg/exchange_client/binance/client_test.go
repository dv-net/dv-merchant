package binance_test

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/pkg/exchange_client/binance"
)

func TestFastestEndpoint(t *testing.T) {
	t.Parallel()
	endpoints := []*url.URL{
		{Host: "api.binance.com", Scheme: "https"},
		{Host: "api-gcp.binance.com", Scheme: "https"},
		{Host: "api1.binance.com", Scheme: "https"},
		{Host: "api2.binance.com", Scheme: "https"},
		{Host: "api3.binance.com", Scheme: "https"},
		{Host: "api4.binance.com", Scheme: "https"},
	}

	for _, endpoint := range endpoints {
		t.Run(endpoint.Host, func(t *testing.T) {
			t.Parallel()
			bCl, err := binance.NewBaseClient(&binance.ClientOptions{
				BaseURL:      endpoint,
				PublicClient: true,
			})
			require.NoError(t, err)
			require.NotNil(t, bCl)
			now := time.Now()
			success, err := bCl.MarketData().GetPing(context.Background())
			require.NoError(t, err)
			require.True(t, success)
			diff := time.Since(now)
			t.Logf("Time taken for %s: %v", endpoint.Host, diff)
		})
	}
}
