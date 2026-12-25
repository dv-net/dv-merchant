package exchange

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/exchange_manager"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_exchange_chains"
	exchangeclient "github.com/dv-net/dv-merchant/pkg/exchange_client"
	"github.com/dv-net/dv-merchant/pkg/logger"
)

type nopLogger struct {
	logger.Logger
}

func (nopLogger) Errorw(string, ...any) {}

type fakeDepositClient struct {
	exchange_manager.IExchangeClient
	errs map[string]error
}

func (f *fakeDepositClient) GetDepositAddresses(_ context.Context, currency, network string) ([]*models.DepositAddressDTO, error) {
	if err := f.errs[currency]; err != nil {
		return nil, err
	}
	return []*models.DepositAddressDTO{{
		Address:          "addr-" + currency,
		Currency:         currency + ".Ethereum",
		Chain:            network,
		InternalCurrency: currency,
	}}, nil
}

func TestFetchNewDepositAddresses(t *testing.T) {
	row := func(ticker string) *repo_exchange_chains.GetEnabledCurrenciesRow {
		return &repo_exchange_chains.GetEnabledCurrenciesRow{
			ID:     pgtype.Text{String: ticker + ".Ethereum", Valid: true},
			Ticker: ticker,
			Chain:  ticker,
		}
	}
	currencies := []*repo_exchange_chains.GetEnabledCurrenciesRow{row("btc"), row("usd1"), row("sand")}
	errServer := errors.New("htx error: server error, 500")

	tests := []struct {
		name       string
		errs       map[string]error
		want       []string
		wantFailed []string
		wantErr    error
	}{
		{name: "all succeed", want: []string{"addr-btc", "addr-usd1", "addr-sand"}, wantFailed: []string{}},
		{
			name:       "failed currency is skipped",
			errs:       map[string]error{"usd1": errServer},
			want:       []string{"addr-btc", "addr-sand"},
			wantFailed: []string{"usd1.Ethereum"},
		},
		{name: "all failed", errs: map[string]error{"btc": errServer, "usd1": errServer, "sand": errServer}, wantErr: errServer},
		{
			name:    "account error stops the update",
			errs:    map[string]error{"usd1": fmt.Errorf("wrapped: %w", exchangeclient.ErrInvalidAPICredentials)},
			wantErr: exchangeclient.ErrInvalidAPICredentials,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{log: nopLogger{}}
			got, failed, err := s.fetchNewDepositAddresses(context.Background(), models.ExchangeSlugHtx, &fakeDepositClient{errs: tt.errs}, currencies)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			addrs := make([]string, 0, len(got))
			for _, a := range got {
				addrs = append(addrs, a.Address)
			}
			require.Equal(t, tt.want, addrs)
			require.Equal(t, tt.wantFailed, failed)
		})
	}

	t.Run("cancelled context stops the update", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		s := &Service{log: nopLogger{}}
		_, _, err := s.fetchNewDepositAddresses(ctx, models.ExchangeSlugHtx, &fakeDepositClient{errs: map[string]error{"usd1": context.Canceled}}, currencies)
		require.ErrorIs(t, err, context.Canceled)
	})
}
