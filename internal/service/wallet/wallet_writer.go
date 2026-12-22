package wallet

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/dv-net/dv-merchant/internal/constants"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/currconv"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_wallets"
	"github.com/dv-net/dv-merchant/pkg/pgtypeutils"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

// walletAddressGenConcurrency bounds parallel address generation across a store's
// currencies. Each cache miss is a round-trip to processing (HD-key derivation),
// so the per-currency loop is fanned out instead of run sequentially.
const walletAddressGenConcurrency = 6

var ErrStoreNotVerified = errors.New("store is not verified")

// StoreWalletWithAddress creates/returns wallet with addresses
func (s *Service) StoreWalletWithAddress(ctx context.Context, dto CreateStoreWalletWithAddressDTO, amountUSD string) (*WithAddressDto, error) {
	var storeOwner *models.User
	walletWithAddress := &WithAddressDto{}

	str, err := s.storage.Stores().GetByID(ctx, dto.StoreID)
	if err != nil {
		return nil, err
	}

	if str.VerificationStatus == constants.StoreVerificationStatusRejected {
		verificationSetting, err := s.settingService.GetRootSetting(ctx, setting.StoreVerificationState)
		if err != nil {
			s.logger.Errorw("error getting root setting", "error", err)
			return nil, err
		}
		if verificationSetting.Value == setting.FlagValueEnabled {
			return nil, ErrStoreNotVerified
		}
	}

	wallet, err := s.getOrCreateWallet(ctx, dto)
	if err != nil {
		return nil, err
	}

	err = func() error {
		feURL, err := s.settingService.GetRootSetting(ctx, setting.MerchantPayFormDomain)
		if err != nil {
			return err
		}

		if err := walletWithAddress.Encode(wallet, feURL.Value); err != nil {
			return fmt.Errorf("failed to encode wallet: %w", err)
		}

		storeOwner, err = s.storage.Users().GetByID(ctx, str.UserID)
		if err != nil {
			return err
		}

		if ownerID := storeOwner.ProcessingOwnerID; !ownerID.Valid {
			return errors.New("store owner processing uuid is not valid")
		}

		currencies, err := s.storage.StoreCurrencies().GetAllByStoreID(ctx, str.ID)
		if err != nil {
			return err
		}

		address, err := s.generateWalletAddresses(ctx, storeOwner, wallet, str, currencies, amountUSD)
		if err != nil {
			return err
		}
		walletWithAddress.Address = address

		rates, err := s.exrateService.GetStoreCurrencyRate(ctx, currencies, str.RateSource.String(), str.RateScale)
		if err != nil {
			return fmt.Errorf("failed to get store currency rate: %w", err)
		}
		walletWithAddress.Rates = rates
		walletWithAddress.AmountUSD = amountUSD

		return nil
	}()
	if err != nil {
		return nil, fmt.Errorf("failed to store wallet with address for store external id %s: %w", dto.StoreExternalID, err)
	}

	return walletWithAddress, nil
}

// getOrCreateWallet returns the wallet of the store client, creating it on the first request.
func (s *Service) getOrCreateWallet(ctx context.Context, dto CreateStoreWalletWithAddressDTO) (*models.Wallet, error) {
	var wallet *models.Wallet
	err := repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		w, err := s.findOrInsertWallet(ctx, dto, repos.WithTx(tx))
		if err != nil {
			return err
		}

		var walletEmail *string
		if w.Email.Valid {
			walletEmail = &w.Email.String
		}
		if err = s.updateWalletMeta(ctx, w, dto.ToCreateParams(), &walletEmail, repos.WithTx(tx)); err != nil {
			return err
		}

		wallet = w
		return nil
	})
	if err != nil {
		return nil, err
	}

	return wallet, nil
}

// findOrInsertWallet must run in a READ COMMITTED transaction: the second lookup has to
// see a wallet committed by a concurrent request while this one was waiting for the lock.
func (s *Service) findOrInsertWallet(ctx context.Context, dto CreateStoreWalletWithAddressDTO, tx repos.Option) (*models.Wallet, error) {
	wallets := s.storage.Wallets(tx)
	params := repo_wallets.GetByStoreParams{
		StoreID:         dto.StoreID,
		StoreExternalID: dto.StoreExternalID,
	}

	w, err := wallets.GetByStore(ctx, params)
	if err == nil {
		return w, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("get wallet by store: %w", err)
	}

	if err = wallets.LockByStore(ctx, repo_wallets.LockByStoreParams(params)); err != nil {
		return nil, fmt.Errorf("lock wallet creation: %w", err)
	}

	w, err = wallets.GetByStore(ctx, params)
	if err == nil {
		return w, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("get wallet by store: %w", err)
	}

	w, err = wallets.Create(ctx, dto.ToCreateParams())
	if err != nil {
		return nil, fmt.Errorf("create wallet: %w", err)
	}

	return w, nil
}

func (s *Service) updateWalletMeta(ctx context.Context, wallet *models.Wallet, params repo_wallets.CreateParams, emailPtr **string, tx ...repos.Option) error {
	if params.UntrustedEmail.Valid && (!wallet.UntrustedEmail.Valid || params.UntrustedEmail.String != wallet.UntrustedEmail.String) {
		if err := s.storage.Wallets(tx...).UpdateUserUntrustedEmail(ctx, repo_wallets.UpdateUserUntrustedEmailParams{
			UntrustedEmail: params.UntrustedEmail,
			ID:             wallet.ID,
		}); err != nil {
			return err
		}
		*emailPtr = &params.UntrustedEmail.String
	}

	if params.Email.Valid && (!wallet.Email.Valid || params.Email.String != wallet.Email.String) {
		if err := s.storage.Wallets(tx...).UpdateUserEmail(ctx, repo_wallets.UpdateUserEmailParams{
			Email: params.Email,
			ID:    wallet.ID,
		}); err != nil {
			return err
		}
		*emailPtr = &params.Email.String
	}

	if params.IpAddress.Valid && (!wallet.IpAddress.Valid || params.IpAddress.String != wallet.IpAddress.String) {
		if err := s.storage.Wallets(tx...).UpdateUserIPAddress(ctx, repo_wallets.UpdateUserIPAddressParams{
			IpAddress: params.IpAddress,
			ID:        wallet.ID,
		}); err != nil {
			return err
		}
	}

	if params.Locale != "" && wallet.Locale != params.Locale {
		if err := s.UpdateLocale(ctx, wallet.ID, params.Locale, tx...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) generateWalletAddresses(ctx context.Context, owner *models.User, wallet *models.Wallet, str *models.Store, currencies []*models.Currency, amount string) ([]*models.WalletAddress, error) {
	nonFiat := make([]*models.Currency, 0, len(currencies))
	currencyIDs := make([]string, 0, len(currencies))
	for _, c := range currencies {
		if c.IsFiat {
			continue
		}
		nonFiat = append(nonFiat, c)
		currencyIDs = append(currencyIDs, c.ID)
	}

	cleanAddresses, err := s.storage.WalletAddresses().GetAllClearByWalletID(ctx, wallet.ID, currencyIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get wallet addresses: %w", err)
	}

	result := make([]*models.WalletAddress, len(nonFiat))
	eg, egCtx := errgroup.WithContext(ctx)
	eg.SetLimit(walletAddressGenConcurrency)
	for i, c := range nonFiat {
		eg.Go(func() error {
			addr, err := s.resolveWalletAddress(egCtx, owner, wallet, c, cleanAddresses)
			if err != nil {
				return fmt.Errorf("failed to get or create wallet address for currency %s: %w", c.ID, err)
			}

			amt, err := s.currConvService.Convert(egCtx, currconv.ConvertDTO{
				Source:     str.RateSource.String(),
				From:       models.CurrencyCodeUSDT,
				To:         c.Code,
				Amount:     amount,
				StableCoin: c.IsStablecoin,
				Scale:      &str.RateScale,
			})
			if err != nil {
				return fmt.Errorf("failed to convert rate source: %w", err)
			}

			addr.Amount = amt
			result[i] = addr
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}

	// Runs after the loop above, so token addresses already exist and processing
	// returns the same per-blockchain address for the native coin.
	if err := s.ensureNativeAddresses(ctx, owner, wallet, nonFiat); err != nil {
		s.logger.Errorw("failed to ensure native wallet addresses", "wallet_id", wallet.ID, "error", err)
	}

	return result, nil
}

// resolveWalletAddress returns the existing clean address for the currency, or
// creates a new one via processing when there is none.
func (s *Service) resolveWalletAddress(ctx context.Context, owner *models.User, wallet *models.Wallet, c *models.Currency, cleanAddresses []*models.WalletAddress) (*models.WalletAddress, error) {
	if idx := slices.IndexFunc(cleanAddresses, func(wa *models.WalletAddress) bool {
		return wa.CurrencyID == c.ID
	}); idx >= 0 {
		addr := cleanAddresses[idx]
		if logErr := s.logProcessingAddressReceived(ctx, addr, pgtypeutils.DecodeText(wallet.IpAddress)); logErr != nil {
			s.logger.Errorw("failed create log to process processing addresses", "error", logErr)
		}
		return addr, nil
	}

	return s.getOrCreateWalletAddress(ctx, owner, wallet, c)
}
