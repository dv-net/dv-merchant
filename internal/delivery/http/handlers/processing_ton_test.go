package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	mxlogger "github.com/dv-net/mx/logger"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/config"
	"github.com/dv-net/dv-merchant/internal/event"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service"
	"github.com/dv-net/dv-merchant/internal/service/callback"
	"github.com/dv-net/dv-merchant/internal/service/currconv"
	"github.com/dv-net/dv-merchant/internal/service/currency"
	"github.com/dv-net/dv-merchant/internal/service/receipts"
	"github.com/dv-net/dv-merchant/internal/service/store"
	"github.com/dv-net/dv-merchant/internal/service/transactions"
	"github.com/dv-net/dv-merchant/internal/service/wallet"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/tools"
	"github.com/dv-net/dv-merchant/pkg/logger"
	"github.com/dv-net/dv-merchant/sql"
	sqlpostgres "github.com/dv-net/dv-merchant/sql/postgres"
)

const (
	tonTestUSDT       = "0:b113a994b5024a16719f69139328eb759596c38a25f59028b146fecdc3621dfe"
	tonTestHot        = "UQDefault-hot-wallet-of-the-client-0000000000000"
	tonTestProcessing = "UQDefault-processing-wallet-000000000000000000000"
	tonTestExternal   = "UQDefault-external-address-0000000000000000000000"
)

// tonTestRate converts everything 1:1.
type tonTestRate struct{ currconv.ICurrencyConvertor }

func (tonTestRate) Convert(_ context.Context, dto currconv.ConvertDTO) (decimal.Decimal, error) {
	return decimal.NewFromString(dto.Amount)
}

type tonTestEnv struct {
	t      *testing.T
	app    *fiber.App
	pool   *pgxpool.Pool
	wallet uuid.UUID
	events map[event.Type]int
}

// newTONTestEnv makes a database with all migrations: the limits of the real columns matter.
func newTONTestEnv(t *testing.T) *tonTestEnv {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set")
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	name := "ton_webhooks_" + uuid.New().String()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		require.NoError(t, err)
		_ = admin.Close(context.Background())
	})

	cfg := admin.Config().Copy()
	cfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, cfg)
	require.NoError(t, err)
	apply := func(sqlText []byte, file string) {
		_, err := conn.PgConn().Exec(ctx, string(sqlText)).ReadAll()
		require.NoError(t, err, file)
	}
	params := sql.PostgresMigrationParams()
	entries, err := params.EmbedFs.ReadDir(params.Path)
	require.NoError(t, err)
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".up.sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, file := range files {
		b, err := params.EmbedFs.ReadFile(params.Path + "/" + file)
		require.NoError(t, err)
		apply(b, file)
	}
	seed, err := sqlpostgres.SeedsFs.ReadFile("seeds/currencies.up.sql")
	require.NoError(t, err)
	apply(seed, "currencies seed")
	// made by the migration tool
	apply([]byte("CREATE TABLE IF NOT EXISTS schema_migrations (version bigint PRIMARY KEY, dirty boolean NOT NULL)"), "schema_migrations")
	require.NoError(t, conn.Close(ctx))

	conf := &config.Config{Postgres: config.PostgresDB{
		Addr: cfg.Host + ":" + uint16String(cfg.Port), DBName: name, User: cfg.User, Password: cfg.Password, MaxOpenConns: 10,
	}}
	conf.KeyValue.Engine = config.KeyValueEngineInMemory
	st, err := storage.InitStore(ctx, conf)
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	l := logger.New("test", mxlogger.Config{})
	env := &tonTestEnv{t: t, pool: st.PSQLConn(), events: map[event.Type]int{}}
	listener := event.New()
	for _, typ := range []event.Type{
		transactions.DepositReceivedEventType, transactions.DepositUnconfirmedEventType, transactions.WithdrawalFromProcessingReceivedEventType,
	} {
		listener.Register(typ, func(event.IEvent) error {
			env.events[typ]++
			return nil
		})
	}

	currencies := currency.New(conf, st)
	txs := transactions.New(l, st, nil, tonTestRate{}, listener, nil)
	stores := store.New(st, currencies, l, nil, nil, nil, nil, false, nil, nil)
	h := NewHandler(&service.Services{
		CurrencyService: currencies,
		CallbackService: callback.New(l, listener, st, txs, txs, stores, tonTestRate{}, receipts.New(st, currencies)),
	}, l)
	env.app = fiber.New(fiber.Config{StructValidator: tools.DefaultStructValidator()})
	env.app.Post("/callback", h.processingCallback)

	updaterCtx, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	go wallet.New(conf, st, l, currencies, nil, nil, nil, nil, nil, nil).Run(updaterCtx, 20*time.Millisecond)

	return env
}

func uint16String(v uint16) string { return decimal.NewFromInt(int64(v)).String() }

func (e *tonTestEnv) exec(query string, args ...any) {
	e.t.Helper()
	_, err := e.pool.Exec(e.t.Context(), query, args...)
	require.NoError(e.t, err)
}

func (e *tonTestEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.pool.QueryRow(e.t.Context(), query, args...).Scan(&n))
	return n
}

// balance waits until the queue of balance updates is processed.
func (e *tonTestEnv) balance(currencyID string) string {
	e.t.Helper()
	require.Eventually(e.t, func() bool { return e.count("SELECT count(*) FROM update_balance_queue") == 0 }, 5*time.Second, 10*time.Millisecond)
	var amount decimal.Decimal
	require.NoError(e.t, e.pool.QueryRow(e.t.Context(), "SELECT amount FROM wallet_addresses WHERE address = $1 AND currency_id = $2", tonTestHot, currencyID).Scan(&amount))
	return amount.String()
}

func (e *tonTestEnv) send(payload string) {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), http.MethodPost, "/callback", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.app.Test(req, fiber.TestConfig{Timeout: 10 * time.Second})
	require.NoError(e.t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	// processing repeats a webhook until it gets 202
	require.Equal(e.t, http.StatusAccepted, resp.StatusCode, "%s\n%s", body, payload)
}

type tonTestMove struct {
	kind, hash, from, to, asset, amount, fee, walletType, requestID string
	system                                                          bool
}

// move is a deposit or transfer webhook, see whevents.EventTransactionPayload of dv-processing.
func (e *tonTestEnv) move(m tonTestMove, status string) string {
	system, wallet, request, key := "false", "", "", ":jetton"
	if m.system {
		system = "true"
	}
	if m.walletType == "hot" {
		wallet = `,"external_wallet_id":"` + e.wallet.String() + `"`
	}
	if m.requestID != "" {
		request = `,"request_id":"` + m.requestID + `"`
	}
	if m.asset == "gram" {
		key = ":native"
	}
	return `{"kind":"` + m.kind + `","is_system":` + system + `,"blockchain":"ton","hash":"` + m.hash + `","network_created_at":"2026-12-24T13:54:56Z",` +
		`"from_address":"` + m.from + `","to_address":"` + m.to + `","amount":"` + m.amount + `","contract_address":"` + m.asset + `","status":"` + status + `",` +
		`"fee":"` + m.fee + `","confirmations":1,"wallet_type":"` + m.walletType + `","tx_uniq_key":"` + strings.Repeat("f", 64) + key + `"` + wallet + request + `}`
}

// change is whevents.BalanceChangePayload of dv-processing.
func (e *tonTestEnv) change(hash, amount, fee string) string {
	return `{"kind":"balance_change","is_system":true,"blockchain":"ton","hash":"` + hash + `","network_created_at":"2026-12-24T13:54:56Z",` +
		`"address":"` + tonTestHot + `","contract_address":"gram","amount":"` + amount + `","fee":"` + fee + `","wallet_type":"hot","external_wallet_id":"` + e.wallet.String() + `"}`
}

func tonTestStatus(requestID, status, step, systemTxs string) string {
	return `{"kind":"transfer_status","is_system":false,"request_id":"` + requestID + `","status":"` + status + `","step":"` + step + `","system_transactions":[` + systemTxs + `],"broadcast":true}`
}

func tonTestSystemTx(requestID, hash, kind, amount, fee string) string {
	return `{"id":"` + uuid.NewString() + `","transfer_id":"` + requestID + `","tx_hash":"` + hash + `","bandwidth_amount":"0","energy_amount":"0","native_token_amount":"` + amount +
		`","native_token_fee":"` + fee + `","tx_type":"` + kind + `","status":"confirmed","step":"sending","created_at":"2026-12-24T13:54:56Z","updated_at":null}`
}

func tonTestHash(c string) string { return strings.Repeat(c, 64) }

// Webhooks of processing go through the real handler, services and schema.
func TestTONWebhooks(t *testing.T) {
	e := newTONTestEnv(t)
	user, storeID, owner := uuid.New(), uuid.New(), uuid.New()
	e.wallet = uuid.New()
	e.exec("INSERT INTO users (id, email, password, processing_owner_id) VALUES ($1, 'ton@example.com', 'x', $2)", user, owner)
	e.exec("INSERT INTO stores (id, user_id, name, currency_id, rate_source) VALUES ($1, $2, 'ton', 'USD', 'binance')", storeID, user)
	e.exec("INSERT INTO wallets (id, store_id, store_external_id) VALUES ($1, $2, 'client')", e.wallet, storeID)
	for _, id := range []string{"GRAM.Ton", "USDT.Ton"} {
		e.exec("INSERT INTO wallet_addresses (wallet_id, user_id, currency_id, blockchain, address) VALUES ($1, $2, $3, 'ton', $4)", e.wallet, user, id, tonTestHot)
	}
	transfer := func(currencyID, from string) string {
		id := uuid.New()
		e.exec(`INSERT INTO transfers (id, user_id, currency_id, status, stage, amount, amount_usd, blockchain, from_addresses, to_addresses)
			VALUES ($1, $2, $3, 'new', 'in_progress', 10, 10, 'ton', $4, $5)`, id, user, currencyID, []string{from}, []string{tonTestExternal})
		return id.String()
	}
	const waiting, completed = string(models.TransactionStatusWaitingConfirmations), string(models.TransactionStatusCompleted)
	var sent []string
	send := func(payloads ...string) {
		t.Helper()
		for _, p := range payloads {
			e.send(p)
			sent = append(sent, p)
		}
	}

	// the client pays 10 USDT, the fee is paid by the jetton wallet
	deposit := tonTestMove{kind: "deposit", hash: tonTestHash("1"), from: tonTestExternal, to: tonTestHot, asset: tonTestUSDT, amount: "10", fee: "0.000130844", walletType: "hot"}
	send(e.move(deposit, waiting), e.move(deposit, completed))
	require.Equal(t, "10", e.balance("USDT.Ton"))
	require.Equal(t, "0", e.balance("GRAM.Ton"))
	require.Equal(t, map[event.Type]int{transactions.DepositUnconfirmedEventType: 1, transactions.DepositReceivedEventType: 1}, e.events)

	// it is withdrawn: the hot wallet is topped up and sends the jetton
	withdrawal := transfer("USDT.Ton", tonTestHot)
	topUp := tonTestMove{kind: "deposit", hash: tonTestHash("2"), from: tonTestProcessing, to: tonTestHot, asset: "gram", amount: "0.06", fee: "0.000051869", walletType: "hot", system: true}
	topUpSent := topUp
	topUpSent.kind, topUpSent.walletType = "transfer", "processing"
	jetton := tonTestMove{kind: "transfer", hash: tonTestHash("4"), from: tonTestHot, to: tonTestExternal, asset: tonTestUSDT, amount: "10", fee: "0.000130844", walletType: "hot", requestID: withdrawal}
	topUpTx := tonTestSystemTx(withdrawal, topUp.hash, "send_burn_base_asset", "0.06", "0.0009")
	jettonTx := tonTestSystemTx(withdrawal, jetton.hash, "transfer", "0", "0.0012")
	send(
		tonTestStatus(withdrawal, "processing", "send_base_asset_for_burn", ""),
		e.move(topUpSent, completed),
		e.move(topUp, waiting),
		tonTestStatus(withdrawal, "processing", "waiting_for_the_first_confirmation", topUpTx),
		// the change comes before the top-up is confirmed
		e.change(tonTestHash("3"), "-0.050569471", "0.000569471"),
	)
	require.Equal(t, "0", e.balance("GRAM.Ton"))
	send(
		e.move(topUp, completed),
		e.move(jetton, waiting), e.move(jetton, completed),
		tonTestStatus(withdrawal, "completed", "send_success_event", topUpTx+","+jettonTx),
	)
	require.Equal(t, "0", e.balance("USDT.Ton"))
	require.Equal(t, "0.00937866", e.balance("GRAM.Ton"), "0.06 - 0.000051869 - 0.050569471")
	require.Equal(t, 1, e.count("SELECT count(*) FROM transfers WHERE id = $1 AND status = 'completed' AND tx_hash = $2", withdrawal, jetton.hash))
	require.Equal(t, 2, e.count("SELECT count(*) FROM transfer_transactions WHERE transfer_id = $1", withdrawal))

	// the client pays 1 GRAM and it is withdrawn entirely
	gram := tonTestMove{kind: "deposit", hash: tonTestHash("5"), from: tonTestExternal, to: tonTestHot, asset: "gram", amount: "1", fee: "0.000051869", walletType: "hot"}
	send(e.move(gram, waiting), e.move(gram, completed))
	require.Equal(t, "1.009326791", e.balance("GRAM.Ton"))
	gramWithdrawal := transfer("GRAM.Ton", tonTestHot)
	gramSent := tonTestMove{kind: "transfer", hash: tonTestHash("7"), from: tonTestHot, to: tonTestExternal, asset: "gram", amount: "1.004326791", fee: "0.000051869", walletType: "hot", requestID: gramWithdrawal}
	send(
		e.change(tonTestHash("6"), "-1.004889205", "0.000562414"),
		e.move(gramSent, completed),
		tonTestStatus(gramWithdrawal, "completed", "send_success_event", ""),
	)
	require.Equal(t, "0.004437586", e.balance("GRAM.Ton"))

	// a payout of the processing wallet
	payout := transfer("USDT.Ton", tonTestProcessing)
	e.exec(`INSERT INTO withdrawal_from_processing_wallets (currency_id, store_id, transfer_id, address_from, address_to, amount, amount_usd)
		VALUES ('USDT.Ton', $1, $2, $3, $4, 3, 3)`, storeID, payout, tonTestProcessing, tonTestExternal)
	payoutSent := tonTestMove{kind: "transfer", hash: tonTestHash("8"), from: tonTestProcessing, to: tonTestExternal, asset: tonTestUSDT, amount: "3", fee: "0.000130844", walletType: "processing", requestID: payout}
	send(e.move(payoutSent, waiting), e.move(payoutSent, completed))

	wantEvents := map[event.Type]int{
		transactions.DepositUnconfirmedEventType: 2, transactions.DepositReceivedEventType: 2, transactions.WithdrawalFromProcessingReceivedEventType: 1,
	}
	require.Equal(t, wantEvents, e.events, "stores are not told about top-ups and balance changes")
	require.Equal(t, 6, e.count("SELECT count(*) FROM transactions"))
	require.Equal(t, 2, e.count("SELECT count(*) FROM wallet_balance_changes"))

	// after a restart of the scanner everything is sent again
	for _, p := range sent {
		e.send(p)
	}
	require.Equal(t, "0", e.balance("USDT.Ton"))
	require.Equal(t, "0.004437586", e.balance("GRAM.Ton"))
	require.Equal(t, 6, e.count("SELECT count(*) FROM transactions"))
	require.Equal(t, 2, e.count("SELECT count(*) FROM wallet_balance_changes"))
	require.Equal(t, wantEvents, e.events)
}
