package callback

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/delivery/http/request/processing_request"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_update_balance_queue"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_wallet_balance_changes"
)

type balanceChangeTestStorage struct {
	storage.IStorage
	pool *pgxpool.Pool
}

func balanceChangeTestTx(opts []repos.Option) pgx.Tx {
	options := &repos.Options{}
	for _, opt := range opts {
		opt(options)
	}
	return options.Tx
}

func (s balanceChangeTestStorage) PSQLConn() *pgxpool.Pool { return s.pool }

func (s balanceChangeTestStorage) WalletBalanceChanges(opts ...repos.Option) repo_wallet_balance_changes.Querier {
	return repo_wallet_balance_changes.New(balanceChangeTestTx(opts))
}

func (s balanceChangeTestStorage) UpdateBalanceQueue(opts ...repos.Option) repo_update_balance_queue.Querier {
	return repo_update_balance_queue.New(balanceChangeTestTx(opts))
}

// The payload is the one dv-processing sends, see whevents.BalanceChangePayload.
const balanceChangePayload = `{"kind":"balance_change","is_system":true,"blockchain":"ton","hash":"aa","network_created_at":"2026-12-24T13:54:56Z",
	"address":"hot","contract_address":"gram","amount":"-0.050842","fee":"0.000842","wallet_type":"hot","external_wallet_id":"x"}`

func TestHandleBalanceChangeCallback(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set")
	}
	ctx := context.Background()
	schema := "balance_change_test_" + uuid.New().String()[:8]
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	exec := func(sql string) {
		t.Helper()
		_, err := pool.Exec(ctx, sql)
		require.NoError(t, err)
	}
	exec("CREATE SCHEMA " + pgx.Identifier{schema}.Sanitize())
	t.Cleanup(func() { exec("DROP SCHEMA " + pgx.Identifier{schema}.Sanitize() + " CASCADE") })
	exec("CREATE TABLE currencies (id varchar(255) PRIMARY KEY)")
	exec("INSERT INTO currencies VALUES ('GRAM.Ton')")
	for _, name := range []string{"20250417080125_update_balance_queue_create_table", "20261224120000_create_wallet_balance_changes"} {
		migration, err := os.ReadFile("../../../sql/postgres/migrations/" + name + ".up.sql")
		require.NoError(t, err)
		exec(string(migration))
	}

	svc := &Service{storage: balanceChangeTestStorage{pool: pool}}
	var dto processing_request.BalanceChangeWebhook
	require.NoError(t, json.Unmarshal([]byte(balanceChangePayload), &dto))
	gram := &models.Currency{ID: "GRAM.Ton"}

	// processing sends it again after a restart of the scanner
	require.NoError(t, svc.HandleBalanceChangeCallback(ctx, dto, gram))
	require.NoError(t, svc.HandleBalanceChangeCallback(ctx, dto, gram))

	var changes, queued int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM wallet_balance_changes
		WHERE address = 'hot' AND tx_hash = 'aa' AND currency_id = 'GRAM.Ton' AND amount = -0.050842 AND fee = 0.000842`).Scan(&changes))
	require.Equal(t, 1, changes)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM update_balance_queue WHERE address = 'hot' AND currency_id = 'GRAM.Ton'").Scan(&queued))
	require.Equal(t, 1, queued)

	require.Error(t, svc.HandleBalanceChangeCallback(ctx, dto, &models.Currency{ID: "USDT.Ton"}))
	tron := dto
	tron.Blockchain = models.BlockchainTron
	require.Error(t, svc.HandleBalanceChangeCallback(ctx, tron, &models.Currency{ID: "TRX.Tron"}))
}
