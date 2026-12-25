package wallet

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_update_balance_queue"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_wallet_addresses"
)

type balanceTestStorage struct {
	storage.IStorage
	pool *pgxpool.Pool
}

func (s balanceTestStorage) WalletAddresses(...repos.Option) repo_wallet_addresses.ICustomQuerier {
	return repo_wallet_addresses.NewCustom(s.pool)
}

// The balance of GRAM is the deposits without their fees and the changes reported by processing: transfers are in
// the changes already. The balance of a jetton is still calculated from transactions.
func TestUpdateBalanceTON(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set")
	}
	ctx := context.Background()
	schema := "balance_test_" + uuid.New().String()[:8]
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	exec("CREATE SCHEMA " + pgx.Identifier{schema}.Sanitize())
	t.Cleanup(func() { exec("DROP SCHEMA " + pgx.Identifier{schema}.Sanitize() + " CASCADE") })
	exec("CREATE TABLE currencies (id varchar(255) PRIMARY KEY)")
	exec("INSERT INTO currencies VALUES ('GRAM.Ton'), ('USDT.Ton')")
	exec("CREATE TABLE transactions (type varchar, from_address varchar, to_address varchar, currency_id varchar, amount numeric(90, 50), fee numeric(90, 50))")
	exec("CREATE TABLE wallet_addresses (address varchar, currency_id varchar, amount numeric(90, 50) NOT NULL DEFAULT 0, updated_at timestamp)")
	migration, err := os.ReadFile("../../../sql/postgres/migrations/20261224120000_create_wallet_balance_changes.up.sql")
	require.NoError(t, err)
	exec(string(migration))
	exec("INSERT INTO wallet_addresses (address, currency_id, amount) VALUES ('hot', 'GRAM.Ton', 7), ('hot', 'USDT.Ton', 7), ('other', 'GRAM.Ton', 7)")

	svc := &Service{storage: balanceTestStorage{pool: pool}}
	chain := models.BlockchainTon
	balance := func(currency string) string {
		t.Helper()
		require.NoError(t, svc.handleUpdateQueue(ctx, &repo_update_balance_queue.GetQueuedWithCurrencyRow{
			UpdateBalanceQueue: models.UpdateBalanceQueue{Address: "hot", CurrencyID: currency},
			Currency:           models.Currency{ID: currency, Blockchain: &chain},
		}, nil))
		var amount decimal.Decimal
		require.NoError(t, pool.QueryRow(ctx, "SELECT amount FROM wallet_addresses WHERE address = 'hot' AND currency_id = $1", currency).Scan(&amount))
		return amount.String()
	}
	transaction := func(kind, from, to, currency, amount, fee string) {
		exec("INSERT INTO transactions VALUES ($1, $2, $3, $4, $5, $6)", kind, from, to, currency, decimal.RequireFromString(amount), decimal.RequireFromString(fee))
	}
	change := func(hash, amount string) {
		exec(`INSERT INTO wallet_balance_changes (blockchain, currency_id, address, tx_hash, amount, fee, network_created_at)
			VALUES ('ton', 'GRAM.Ton', 'hot', $1, $2, 0, now())`, hash, decimal.RequireFromString(amount))
	}

	transaction("deposit", "client", "hot", "USDT.Ton", "10", "0.00013")
	// the jetton is sent before the top-up is confirmed
	change("jetton", "-0.050842")
	require.Equal(t, "0", balance("GRAM.Ton"), "never negative")
	transaction("deposit", "processing", "hot", "GRAM.Ton", "0.06", "0.00005")
	transaction("transfer", "hot", "cold", "USDT.Ton", "10", "0.00013")
	require.Equal(t, "0.009108", balance("GRAM.Ton"))
	require.Equal(t, "0", balance("USDT.Ton"), "the fees of a jetton are not paid in it")

	// GRAM is sent: the transfer is not subtracted twice
	change("gram", "-0.009108")
	transaction("transfer", "hot", "cold", "GRAM.Ton", "0.008", "0.0001")
	require.Equal(t, "0", balance("GRAM.Ton"))

	var other decimal.Decimal
	require.NoError(t, pool.QueryRow(ctx, "SELECT amount FROM wallet_addresses WHERE address = 'other'").Scan(&other))
	require.Equal(t, "7", other.String())
}
