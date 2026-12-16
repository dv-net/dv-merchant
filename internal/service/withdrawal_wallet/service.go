package withdrawal_wallet

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/dv-net/dv-merchant/internal/service/processing"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_multi_withdrawal_rules"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_withdrawal_wallet_addresses"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/currconv"
	"github.com/dv-net/dv-merchant/internal/service/currency"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_withdrawal_wallets"
	"github.com/dv-net/dv-merchant/pkg/logger"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
)

type IWithdrawalWalletService interface {
	GetWalletByID(ctx context.Context, id uuid.UUID) (*models.WithdrawalWallet, error)
	GetWithdrawalWallets(ctx context.Context, usr *models.User) ([]*WithdrawalWithAddress, error)
	GetWithdrawalWalletsByCurrencyID(ctx context.Context, usr *models.User, currencyID string, opts ...repos.Option) (*WithdrawalWithAddress, error)
	UpdateWithdrawalRules(ctx context.Context, dto UpdateRulesDTO) error

	GetAddressByID(ctx context.Context, id uuid.UUID) (*models.WithdrawalWalletAddress, error)
	BatchCreateOrUpdateWallet(ctx context.Context, user *models.User, dto UpdateAddressesListDTO) error
	DeleteAddress(ctx context.Context, walletAddressID uuid.UUID, user *models.User, totp string) error
	BatchDelete(ctx context.Context, withdrawalWalletID uuid.UUID, addressesIDs []uuid.UUID, user *models.User, totp string) error
	BatchDeleteOfUser(ctx context.Context, addressesIDs []uuid.UUID, user *models.User, totp string) error
	EnsureNotDepositAddresses(ctx context.Context, addrs []string, opts ...repos.Option) error
}

type Service struct {
	storage                 storage.IStorage
	logger                  logger.Logger
	currencyService         currency.ICurrency
	currConvService         currconv.ICurrencyConvertor
	processingWalletService processing.IProcessingWallet
}

func New(
	storage storage.IStorage,
	logger logger.Logger,
	currencyService currency.ICurrency,
	currConvService currconv.ICurrencyConvertor,
	processingWalletService processing.IProcessingWallet,
) *Service {
	return &Service{
		storage:                 storage,
		logger:                  logger,
		currencyService:         currencyService,
		currConvService:         currConvService,
		processingWalletService: processingWalletService,
	}
}

func (s *Service) GetWithdrawalWallets(ctx context.Context, usr *models.User) ([]*WithdrawalWithAddress, error) {
	wallets, err := s.storage.WithdrawalWallets().GetWithdrawalWallets(ctx, usr.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get withdrawal wallets: %w", err)
	}

	availableCurrencies, err := s.currencyService.GetCurrenciesEnabled(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get currencies: %w", err)
	}

	walletMap := make(map[string]*models.WithdrawalWallet, len(wallets))
	for _, wallet := range wallets {
		walletMap[wallet.CurrencyID] = wallet
	}

	data := make([]*WithdrawalWithAddress, 0, len(availableCurrencies))

	for _, c := range availableCurrencies {
		mCurrency := models.CurrencyShort{
			ID:            c.ID,
			Code:          c.Code,
			Precision:     c.Precision,
			Name:          c.Name,
			Blockchain:    c.Blockchain,
			IsBitcoinLike: c.Blockchain.IsBitcoinLike(),
			IsEVMLike:     c.Blockchain.IsEVMLike(),
			IsStableCoin:  c.IsStablecoin,
		}

		wallet, exists := walletMap[c.ID]
		if !exists {
			wallet, err = s.createWithdrawalWallet(ctx, c, usr)
			if err != nil {
				return nil, fmt.Errorf("failed to create withdrawal wallet for currency %s: %w", c.ID, err)
			}
		}

		withdrawalWithAddress, err := s.buildWithdrawalWithAddress(ctx, wallet, usr, &mCurrency)
		if err != nil {
			return nil, err
		}

		data = append(data, withdrawalWithAddress)
	}

	return data, nil
}

func (s *Service) GetWithdrawalWalletsByCurrencyID(ctx context.Context, usr *models.User, currencyID string, opts ...repos.Option) (*WithdrawalWithAddress, error) {
	c, err := s.currencyService.GetCurrencyByID(ctx, currencyID)
	if err != nil {
		return nil, fmt.Errorf("currency not found: %s: %w", currencyID, err)
	}

	wallet, err := s.storage.WithdrawalWallets(opts...).GetWithdrawalWalletByCurrency(ctx, repo_withdrawal_wallets.GetWithdrawalWalletByCurrencyParams{
		UserID:     usr.ID,
		CurrencyID: currencyID,
	})

	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("failed to get withdrawal wallets by currency %s: %w", currencyID, err)
	}

	if errors.Is(err, pgx.ErrNoRows) {
		wallet, err = s.createWithdrawalWallet(ctx, c, usr, opts...)
		if err != nil {
			return nil, fmt.Errorf("failed to create withdrawal wallet for currency %s: %w", currencyID, err)
		}
	}

	mCurrency := models.CurrencyShort{
		ID:            c.ID,
		Code:          c.Code,
		Precision:     c.Precision,
		Name:          c.Name,
		Blockchain:    c.Blockchain,
		IsBitcoinLike: c.Blockchain.IsBitcoinLike(),
		IsEVMLike:     c.Blockchain.IsEVMLike(),
		IsStableCoin:  c.IsStablecoin,
	}

	return s.buildWithdrawalWithAddress(ctx, wallet, usr, &mCurrency, opts...)
}

func (s *Service) UpdateWithdrawalRules(ctx context.Context, dto UpdateRulesDTO) error {
	updateParams := repo_withdrawal_wallets.UpdateParams{
		WithdrawalEnabled:       dto.WithdrawalEnabled,
		WithdrawalMinBalance:    dto.WithdrawalMinBalance,
		WithdrawalMinBalanceUsd: dto.WithdrawalMinBalanceUsd,
		WithdrawalInterval:      dto.WithdrawalInterval,
		CurrencyID:              dto.Currency.ID,
		UserID:                  dto.UserID,
	}
	if err := updateParams.Validate(); err != nil {
		return err
	}

	return repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		withdrawalWallet, err := s.storage.WithdrawalWallets(repos.WithTx(tx)).Update(ctx, updateParams)
		if err != nil {
			return err
		}

		if dto.MultiWithdrawal == nil {
			return s.storage.MultiWithdrawalRules(repos.WithTx(tx)).RemoveByWalletID(ctx, withdrawalWallet.ID)
		}

		if !dto.Currency.Blockchain.IsBitcoinLike() {
			return fmt.Errorf("multi withdrawal rules supported only for bitcoin-like chains")
		}

		multiWithdrawalsParam := repo_multi_withdrawal_rules.CreateOrUpdateParams{
			WithdrawalWalletID: withdrawalWallet.ID,
			Mode:               dto.MultiWithdrawal.Mode,
		}

		if dto.MultiWithdrawal.ManualAddress != nil && *dto.MultiWithdrawal.ManualAddress != "" {
			exists, err := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).CheckAddressExists(
				ctx,
				repo_withdrawal_wallet_addresses.CheckAddressExistsParams{
					WithdrawalWalletID: withdrawalWallet.ID,
					Address:            *dto.MultiWithdrawal.ManualAddress,
				},
			)

			if !exists || err != nil {
				return fmt.Errorf("failed to find cold wallet in approved addresses")
			}

			multiWithdrawalsParam.ManualAddress = pgtype.Text{Valid: true, String: *dto.MultiWithdrawal.ManualAddress}
		}

		return s.storage.MultiWithdrawalRules(repos.WithTx(tx)).CreateOrUpdate(ctx, multiWithdrawalsParam)
	})
}

func (s *Service) DeleteAddress(ctx context.Context, walletAddressID uuid.UUID, user *models.User, totp string) error {
	walletAddress, err := s.GetAddressByID(ctx, walletAddressID)
	if err != nil {
		return err
	}

	return s.BatchDelete(ctx, walletAddress.WithdrawalWalletID, []uuid.UUID{walletAddressID}, user, totp)
}

// BatchDelete soft-deletes addresses of the given withdrawal wallet and syncs the processing whitelist.
// Fails if any of the addresses does not belong to the wallet or is already deleted.
func (s *Service) BatchDelete(ctx context.Context, withdrawalWalletID uuid.UUID, addressesIDs []uuid.UUID, user *models.User, totp string) error {
	return repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		deleted, err := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).SoftBatchDelete(
			ctx,
			repo_withdrawal_wallet_addresses.SoftBatchDeleteParams{
				WalletID: withdrawalWalletID,
				Ids:      addressesIDs,
			},
		)
		if err != nil {
			return fmt.Errorf("soft batch delete withdrawal wallet addresses: %w", err)
		}
		if deleted != int64(len(addressesIDs)) {
			return ErrAddressesNotFound
		}

		// A manual multi-withdrawal rule must not point to a removed address.
		if err = s.storage.MultiWithdrawalRules(repos.WithTx(tx)).DisableIfManualAddressMissing(ctx, withdrawalWalletID); err != nil {
			return fmt.Errorf("disable multi withdrawal rule: %w", err)
		}

		if err = s.updateProcessingWithdrawalWalletWhitelist(ctx, withdrawalWalletID, user, totp, tx); err != nil {
			return fmt.Errorf("update withdrawal wallet %s whitelist: %w", withdrawalWalletID, err)
		}
		return nil
	})
}

// BatchDeleteOfUser soft-deletes addresses of any withdrawal wallets of the user and syncs the
// processing whitelist of all touched blockchains in one call, so one code is enough. The blockchains
// must be of one chain family (all EVM, or Tron, ...): processing refuses a mix before checking the code.
// Fails if any of the addresses does not belong to the user or is already deleted.
func (s *Service) BatchDeleteOfUser(ctx context.Context, addressesIDs []uuid.UUID, user *models.User, totp string) error {
	return repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		deleted, err := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).SoftBatchDeleteOfUser(
			ctx,
			repo_withdrawal_wallet_addresses.SoftBatchDeleteOfUserParams{
				UserID: user.ID,
				Ids:    addressesIDs,
			},
		)
		if err != nil {
			return fmt.Errorf("soft batch delete withdrawal wallet addresses: %w", err)
		}
		if len(deleted) != len(addressesIDs) {
			return ErrAddressesNotFound
		}

		walletIDs := make(map[uuid.UUID]struct{}, len(deleted))
		blockchains := make(map[models.Blockchain]struct{}, len(deleted))
		for _, row := range deleted {
			walletIDs[row.WithdrawalWalletID] = struct{}{}
			blockchains[row.Blockchain] = struct{}{}
		}

		// A manual multi-withdrawal rule must not point to a removed address.
		for walletID := range walletIDs {
			if err = s.storage.MultiWithdrawalRules(repos.WithTx(tx)).DisableIfManualAddressMissing(ctx, walletID); err != nil {
				return fmt.Errorf("disable multi withdrawal rule of wallet %s: %w", walletID, err)
			}
		}

		items := make([]processing.ColdWalletsOfBlockchain, 0, len(blockchains))
		for _, blockchain := range slices.Sorted(maps.Keys(blockchains)) {
			addresses, err := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).GetWithdrawalWalletsByBlockchain(ctx, repo_withdrawal_wallet_addresses.GetWithdrawalWalletsByBlockchainParams{
				Blockchain: blockchain,
				UserID:     user.ID,
			})
			if err != nil {
				return fmt.Errorf("get withdrawal wallet addresses of %s: %w", blockchain, err)
			}
			// an empty list clears the whitelist of the blockchain (the last address was removed)
			items = append(items, processing.ColdWalletsOfBlockchain{Blockchain: blockchain, Addresses: addresses})
		}

		err = s.processingWalletService.AttachOwnerColdWallets(ctx, processing.AttachOwnerColdWalletsParams{
			OwnerID: user.ProcessingOwnerID.UUID,
			Items:   items,
			TOTP:    totp,
		})
		if err != nil {
			return fmt.Errorf("update withdrawal wallets processing whitelist: %w", err)
		}
		return nil
	})
}

func (s *Service) GetAddressByID(ctx context.Context, id uuid.UUID) (*models.WithdrawalWalletAddress, error) {
	address, err := s.storage.WithdrawalWalletAddresses().GetById(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get withdrawal wallet address: %w", err)
	}

	return address, nil
}

func (s *Service) GetWalletByID(ctx context.Context, id uuid.UUID) (*models.WithdrawalWallet, error) {
	wallet, err := s.storage.WithdrawalWallets().GetById(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get withdrawal wallet address: %w", err)
	}

	return wallet, nil
}

func (s *Service) BatchCreateOrUpdateWallet(ctx context.Context, user *models.User, dto UpdateAddressesListDTO) error {
	err := repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		if len(dto.Addresses) > 0 {
			addrs := make([]string, 0, len(dto.Addresses))
			for _, a := range dto.Addresses {
				addrs = append(addrs, a.Address)
			}

			if err := s.EnsureNotDepositAddresses(ctx, addrs, repos.WithTx(tx)); err != nil {
				return err
			}
		}

		// create/replace addresses
		if err := s.processWalletAddresses(ctx, dto.Addresses, dto.WalletID, tx); err != nil {
			return fmt.Errorf("process wallet addresses :%w", err)
		}

		if err := s.storage.MultiWithdrawalRules(repos.WithTx(tx)).DisableIfManualAddressMissing(ctx, dto.WalletID); err != nil {
			return fmt.Errorf("disable multi withdrawal rule: %w", err)
		}

		// Update processing whitelist
		if err := s.updateProcessingWithdrawalWalletWhitelist(ctx, dto.WalletID, user, dto.TOTP, tx); err != nil {
			return fmt.Errorf("failed to update processing wallet whitelist: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("batch create or update wallet addresses failed: %w", err)
	}

	return nil
}

func (s *Service) processWalletAddresses(ctx context.Context, list []AddressDTO, walletID uuid.UUID, tx pgx.Tx) error {
	params := make([]repo_withdrawal_wallet_addresses.UpdateListParams, 0, len(list))
	actualAddresses := make([]string, 0, len(list))
	for _, dto := range list {
		params = append(params, repo_withdrawal_wallet_addresses.UpdateListParams{
			Address:            dto.Address,
			Name:               dto.Name,
			WithdrawalWalletID: walletID,
			ForFlagged:         dto.ForFlagged,
		})
		actualAddresses = append(actualAddresses, dto.Address)
	}

	deleteParams := repo_withdrawal_wallet_addresses.SoftDeleteUnmatchedByAddressParams{
		WalletID: walletID,
		Address:  actualAddresses,
	}
	if err := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).SoftDeleteUnmatchedByAddress(ctx, deleteParams); err != nil {
		return fmt.Errorf("remove unmatched addresses: %w", err)
	}

	errChan := make(chan error, len(params))
	result := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).UpdateList(ctx, params)

	wg := sync.WaitGroup{}
	wg.Add(len(params))

	result.Exec(func(_ int, err error) {
		defer wg.Done()
		errChan <- err
	})

	go func() {
		wg.Wait()
		close(errChan)
	}()

	for err := range errChan {
		if err != nil {
			return fmt.Errorf("batch create withdrawal wallets: %w", err)
		}
	}

	return nil
}

func (s *Service) updateProcessingWithdrawalWalletWhitelist(ctx context.Context, withdrawalWalletID uuid.UUID, user *models.User, totp string, tx pgx.Tx) error {
	wallet, err := s.storage.WithdrawalWallets(repos.WithTx(tx)).GetById(ctx, withdrawalWalletID)
	if err != nil {
		return fmt.Errorf("failed to get withdrawal wallet: %w", err)
	}
	address, err := s.storage.WithdrawalWalletAddresses(repos.WithTx(tx)).GetWithdrawalWalletsByBlockchain(ctx, repo_withdrawal_wallet_addresses.GetWithdrawalWalletsByBlockchainParams{
		Blockchain: wallet.Blockchain,
		UserID:     wallet.UserID,
	})
	if err != nil {
		return fmt.Errorf("failed to get withdrawal wallet addresses: %w", err)
	}
	params := processing.AttachOwnerColdWalletsParams{
		OwnerID:    user.ProcessingOwnerID.UUID,
		Blockchain: wallet.Blockchain,
		Addresses:  address,
		TOTP:       totp,
	}

	err = s.processingWalletService.AttachOwnerColdWallets(ctx, params)
	if err != nil {
		return fmt.Errorf("update withdrawal wallet processing whitelist: %w", err)
	}
	return nil
}

func (s *Service) createWithdrawalWallet(ctx context.Context, c *models.Currency, usr *models.User, opts ...repos.Option) (newWallet *models.WithdrawalWallet, err error) {
	var withdrawalMinBalance decimal.Decimal
	if c.IsStablecoin {
		withdrawalMinBalance = decimal.NewFromInt(1)
	} else {
		withdrawalMinBalance, err = s.currConvService.Convert(ctx, currconv.ConvertDTO{
			Source:     usr.RateSource.String(),
			From:       models.CurrencyCodeUSDT,
			To:         c.Code,
			Amount:     "1",
			StableCoin: false,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to convert min balance: %w", err)
		}
	}

	params := repo_withdrawal_wallets.CreateParams{
		UserID:                  usr.ID,
		CurrencyID:              c.ID,
		Blockchain:              *c.Blockchain,
		WithdrawalEnabled:       models.WithdrawalStatusEnabled.String(),
		WithdrawalMinBalance:    decimal.NullDecimal{Decimal: withdrawalMinBalance, Valid: withdrawalMinBalance.IsPositive()},
		WithdrawalMinBalanceUsd: decimal.NullDecimal{Decimal: decimal.NewFromInt(1), Valid: true},
		WithdrawalInterval:      models.WithdrawalIntervalNever.String(),
	}

	newWallet, err = s.storage.WithdrawalWallets(opts...).Create(ctx, params)
	if err != nil {
		s.logger.Errorw("Failed to create withdrawal wallet",
			"user_id", usr.ID,
			"currency_id", c.ID,
			"error", err)
		return nil, fmt.Errorf("failed to create withdrawal wallet for currency %s: %w", c.ID, err)
	}
	return newWallet, nil
}

func (s *Service) buildWithdrawalWithAddress(ctx context.Context, wallet *models.WithdrawalWallet, usr *models.User, currency *models.CurrencyShort, opts ...repos.Option) (*WithdrawalWithAddress, error) {
	addresses, err := s.storage.WithdrawalWalletAddresses(opts...).GetAddresses(ctx, wallet.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("failed to get withdrawal addresses: %w", err)
	}

	multiWithdrawalRules, err := s.storage.MultiWithdrawalRules(opts...).GetByWalletID(ctx, wallet.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("failed to get multi withdrawal rules: %w", err)
	}

	multiRuleDTO := MultiWithdrawalRuleDTO{
		Mode: multiWithdrawalRules.Mode,
	}
	if multiWithdrawalRules.ManualAddress.Valid {
		multiRuleDTO.ManualAddress = &multiWithdrawalRules.ManualAddress.String
	}

	var rate decimal.Decimal
	if currency.IsStableCoin {
		rate = decimal.NewFromInt(1)
	} else {
		rate, err = s.currConvService.Convert(ctx, currconv.ConvertDTO{
			Source:     usr.RateSource.String(),
			From:       currency.Code,
			To:         models.CurrencyCodeUSDT,
			Amount:     "1",
			StableCoin: false,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to convert min balance: %w", err)
		}
	}

	return &WithdrawalWithAddress{
		ID:               wallet.ID,
		Status:           models.WithdrawalStatus(wallet.WithdrawalEnabled),
		MinBalanceNative: wallet.WithdrawalMinBalance,
		MinBalanceUsd:    wallet.WithdrawalMinBalanceUsd,
		Interval:         models.WithdrawalInterval(wallet.WithdrawalInterval),
		Rate:             rate,
		Currency:         *currency,
		Addressees:       addresses,
		MultiWithdrawal:  multiRuleDTO,
	}, nil
}

func (s *Service) EnsureNotDepositAddresses(ctx context.Context, addrs []string, opts ...repos.Option) error {
	lowered := make([]string, 0, len(addrs))
	for _, a := range addrs {
		lowered = append(lowered, strings.ToLower(a))
	}

	found, err := s.storage.WalletAddresses(opts...).FindExistingAddresses(ctx, lowered)
	if err != nil {
		return fmt.Errorf("check deposit addresses: %w", err)
	}
	if len(found) > 0 {
		return fmt.Errorf("%w: %s", ErrDepositAddressNotAllowed, found[0])
	}
	return nil
}
