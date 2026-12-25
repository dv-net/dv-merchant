package exrate_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/service/exrate"
	"github.com/dv-net/dv-merchant/pkg/logger"
)

// Exchanges keep delisted pairs in the list with a zero price: the pairs after them are still loaded.
func TestFetchersSkipPairsWithoutPrice(t *testing.T) {
	type newFetcher func(string, []string, *http.Client, logger.Logger) exrate.IFetcher
	tests := map[string]struct {
		fetcher newFetcher
		body    string
	}{
		"binance": {exrate.NewBinanceFetcher, `[{"symbol":"DAIUSDT","price":"0.00000000"},{"symbol":"GRAMUSDT","price":"0.5"}]`},
		"bybit":   {exrate.NewBybitFetcher, `{"result":{"list":[{"symbol":"DAIUSDT","lastPrice":"0"},{"symbol":"GRAMUSDT","lastPrice":"0.5"}]}}`},
		"gate":    {exrate.NewGateioFetcher, `[{"currency_pair":"DAI_USDT","last":"0"},{"currency_pair":"GRAM_USDT","last":"0.5"}]`},
		"mexc":    {exrate.NewMexcFetcher, `[{"symbol":"DAIUSDT","price":"0"},{"symbol":"GRAMUSDT","price":"0.5"}]`},
		"bingx":   {exrate.NewBingxFetcher, `{"code":0,"data":[{"symbol":"DAI-USDT","lastPrice":0},{"symbol":"GRAM-USDT","lastPrice":0.5}]}`},
		"bitget":  {exrate.NewBitgetFetcher, `{"code":"00000","data":[{"symbol":"DAIUSDT","askPr":"0"},{"symbol":"GRAMUSDT","askPr":"0.5"}]}`},
		"htx":     {exrate.NewHtxFetcher, `{"status":"ok","data":[{"symbol":"daiusdt","ask":0},{"symbol":"gramusdt","ask":0.5}]}`},
		"okx":     {exrate.NewOkxFetcher, `{"code":"0","data":[{"instId":"DAI-USDT","idxPx":""},{"instId":"GRAM-USDT","idxPx":"0.5"}]}`},
		"kucoin":  {exrate.NewKucoinFetcher, `{"code":"200000","data":{"ticker":[{"symbol":"DAI-USDT","last":null},{"symbol":"GRAM-USDT","last":"0.5"}]}}`},
	}
	cf := exrate.NewCurrencyFilter(exrate.CurrencyList{
		{Code: "DAI", IsStable: true}, {Code: "GRAM"}, {Code: "USDT", IsStable: true},
	})

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)

			out := make(chan exrate.ExRate, 10)
			f := tt.fetcher(srv.URL, nil, &http.Client{Timeout: 5 * time.Second}, newTestLogger())
			require.NoError(t, f.Fetch(t.Context(), cf, out))
			close(out)

			pairs := map[string]bool{} // okx is asked once per quote currency
			for r := range out {
				require.Equal(t, name, r.Source)
				pairs[r.From+"/"+r.To] = true
			}
			require.Equal(t, map[string]bool{"GRAM/USDT": true, "USDT/GRAM": true}, pairs)
		})
	}
}
