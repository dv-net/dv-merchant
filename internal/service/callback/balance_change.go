package callback

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/dv-net/dv-merchant/internal/delivery/http/request/processing_request"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_update_balance_queue"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_wallet_balance_changes"
)

// HandleBalanceChangeCallback saves what a transaction of a hot wallet has changed in its native
// balance besides a deposit and its fee, and updates the balance. Stores are not notified.
func (s *Service) HandleBalanceChangeCallback(ctx context.Context, dto processing_request.BalanceChangeWebhook, currency *models.Currency) error {
	native, err := dto.Blockchain.NativeCurrency()
	if err != nil {
		return fmt.Errorf("get native currency: %w", err)
	}
	// the balances of the others are calculated from transactions, the change would be ignored
	if !dto.Blockchain.ReportsBalanceChanges() || currency.ID != native || dto.WalletType != models.WalletTypeHot {
		return fmt.Errorf("unexpected balance change of %s on %s wallet in %s", currency.ID, dto.WalletType, dto.Blockchain)
	}

	return repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		created, err := s.storage.WalletBalanceChanges(repos.WithTx(tx)).Create(ctx, repo_wallet_balance_changes.CreateParams{
			Blockchain:       dto.Blockchain,
			CurrencyID:       currency.ID,
			Address:          dto.Address,
			TxHash:           dto.Hash,
			Amount:           dto.Amount,
			Fee:              dto.Fee,
			NetworkCreatedAt: pgtype.Timestamp{Time: dto.NetworkCreatedAt, Valid: true},
		})
		if err != nil {
			return fmt.Errorf("save balance change: %w", err)
		}
		if created == 0 {
			return nil
		}

		if _, err := s.storage.UpdateBalanceQueue(repos.WithTx(tx)).Create(ctx, repo_update_balance_queue.CreateParams{
			CurrencyID: currency.ID,
			Address:    dto.Address,
		}); err != nil {
			return fmt.Errorf("enqueue address balance: %w", err)
		}

		return nil
	})
}
