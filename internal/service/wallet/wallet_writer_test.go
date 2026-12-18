package wallet

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_wallets"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// walletTestStorage is a storage with only the wallets table.
type walletTestStorage struct {
	storage.IStorage
	pool *pgxpool.Pool
}

func (s walletTestStorage) PSQLConn() *pgxpool.Pool { return s.pool }

func (s walletTestStorage) Wallets(opts ...repos.Option) repo_wallets.ICustomQuerier {
	options := &repos.Options{}
	for _, opt := range opts {
		opt(options)
	}
	if options.Tx != nil {
		return repo_wallets.NewCustom(options.Tx)
	}
	return repo_wallets.NewCustom(s.pool)
}

// newWalletTestService needs a real Postgres (TEST_POSTGRES_DSN): the race is between
// transactions. Everything is created in a separate schema, dropped after the test.
func newWalletTestService(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set")
	}
	ctx := context.Background()
	schema := "wallet_test_" + uuid.New().String()[:8]

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.MaxConns = 20
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	_, err = pool.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := pool.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		require.NoError(t, err)
	})
	_, err = pool.Exec(ctx, `CREATE TABLE wallets (
		id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		store_id          uuid NOT NULL,
		store_external_id varchar(255) NOT NULL,
		created_at        timestamp,
		updated_at        timestamp,
		deleted_at        timestamp,
		email             varchar(255),
		ip_address        varchar(255),
		untrusted_email   varchar(255),
		locale            varchar(10) NOT NULL DEFAULT 'en'
	)`)
	require.NoError(t, err)

	return &Service{storage: walletTestStorage{pool: pool}}, pool
}

func TestGetOrCreateWallet_Concurrent(t *testing.T) {
	svc, pool := newWalletTestService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const clients, requests = 20, 10
	for range clients {
		dto := CreateStoreWalletWithAddressDTO{StoreID: uuid.New(), StoreExternalID: uuid.NewString()}

		ids := make([]uuid.UUID, requests)
		errs := make([]error, requests)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range requests {
			wg.Go(func() {
				<-start
				w, err := svc.getOrCreateWallet(ctx, dto)
				if err != nil {
					errs[i] = err
					return
				}
				ids[i] = w.ID
			})
		}
		close(start)
		wg.Wait()

		for i := range requests {
			require.NoError(t, errs[i])
			require.Equal(t, ids[0], ids[i])
		}
		var count int
		require.NoError(t, pool.QueryRow(ctx,
			"SELECT count(*) FROM wallets WHERE store_id = $1 AND store_external_id = $2",
			dto.StoreID, dto.StoreExternalID).Scan(&count))
		require.Equal(t, 1, count)
	}
}

func TestGetOrCreateWallet_ExistingDuplicates(t *testing.T) {
	svc, pool := newWalletTestService(t)
	ctx := context.Background()
	dto := CreateStoreWalletWithAddressDTO{StoreID: uuid.New(), StoreExternalID: uuid.NewString()}

	insert := `INSERT INTO wallets (store_id, store_external_id, created_at)
		VALUES ($1, $2, $3) RETURNING id`
	now := time.Now().UTC()
	var newer, oldest uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, insert, dto.StoreID, dto.StoreExternalID, now).Scan(&newer))
	require.NoError(t, pool.QueryRow(ctx, insert, dto.StoreID, dto.StoreExternalID, now.Add(-time.Second)).Scan(&oldest))

	for _, locale := range []string{"de", "fr", "es"} {
		dto.Locale = &locale
		w, err := svc.getOrCreateWallet(ctx, dto)
		require.NoError(t, err)
		require.Equal(t, oldest, w.ID)
	}
}

func TestGetOrCreateWallet_LookupErrorDoesNotCreate(t *testing.T) {
	svc, pool := newWalletTestService(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, "ALTER TABLE wallets RENAME COLUMN deleted_at TO removed_at")
	require.NoError(t, err)

	_, err = svc.getOrCreateWallet(ctx, CreateStoreWalletWithAddressDTO{StoreID: uuid.New(), StoreExternalID: "client"})
	require.ErrorContains(t, err, "get wallet by store")
}
