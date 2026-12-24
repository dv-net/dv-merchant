package refund

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/notify"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_blocked_transactions"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_notification_send_queue"
	"github.com/dv-net/dv-merchant/pkg/aml/providers"
	"github.com/dv-net/dv-merchant/pkg/logger"

	"github.com/jackc/pgx/v5"
)

const (
	reminderInterval = time.Minute
	reminderMaxItems = 100
)

// reminderSettings reads the settings used by the refund reminders
type reminderSettings interface {
	GetRootSetting(ctx context.Context, name string) (*models.Setting, error)
	GetStoreModelSetting(ctx context.Context, name string, model setting.IModelSetting) (*models.Setting, error)
}

// IReminder is the background worker of the refund reminders
type IReminder interface {
	Run(ctx context.Context)
}

var _ IReminder = (*Reminder)(nil)

// Reminder emails the payers of blocked deposits once a day, at the time of the block, until
// a refund is requested or the storage period ends
type Reminder struct {
	logger      logger.Logger
	storage     storage.IStorage
	settings    reminderSettings
	storageDays int32
}

func NewReminder(log logger.Logger, st storage.IStorage, settings reminderSettings, storageDays int32) *Reminder {
	return &Reminder{
		logger:      log,
		storage:     st,
		settings:    settings,
		storageDays: storageDays,
	}
}

// Run periodically enqueues the due reminders
func (r *Reminder) Run(ctx context.Context) {
	ticker := time.NewTicker(reminderInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := r.SendDue(ctx); err != nil {
				r.logger.Errorw("failed to send refund reminders", "error", err)
			}
		}
	}
}

// SendDue enqueues all reminders which are due now
func (r *Reminder) SendDue(ctx context.Context) error {
	payFormURL := r.payFormURL(ctx)

	for {
		claimed, err := r.sendBatch(ctx, payFormURL)
		if err != nil {
			return err
		}
		if claimed < reminderMaxItems {
			return nil
		}
	}
}

// sendBatch moves the due reminders to the next day and enqueues their emails in one transaction:
// a reminder is neither lost nor enqueued twice
func (r *Reminder) sendBatch(ctx context.Context, payFormURL *url.URL) (int, error) {
	var claimed int

	err := repos.BeginTxFunc(ctx, r.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		rows, err := r.storage.BlockedTransactions(repos.WithTx(tx)).ClaimRefundReminders(ctx, repo_blocked_transactions.ClaimRefundRemindersParams{
			StorageDays: r.storageDays,
			MaxItems:    reminderMaxItems,
		})
		if err != nil {
			return fmt.Errorf("claim refund reminders: %w", err)
		}
		claimed = len(rows)

		for _, row := range rows {
			// only the wallet email is used: daily emails must not go to an untrusted address
			if !row.ShouldSend || row.Email.String == "" || !r.enabledForStore(ctx, row) {
				continue
			}

			payload, err := newReminderPayload(row, payFormURL, r.storageDays).Encode()
			if err != nil {
				return fmt.Errorf("encode refund reminder: %w", err)
			}

			_, err = r.storage.NotificationSendQueue(repos.WithTx(tx)).Create(ctx, repo_notification_send_queue.CreateParams{
				Destination: row.Email.String,
				Type:        models.NotificationTypeAMLRefund,
				Parameters:  payload,
				Channel:     models.EmailDeliveryChannel,
				Args:        &models.NotificationArgs{StoreID: new(row.StoreID)},
			})
			if err != nil {
				return fmt.Errorf("enqueue refund reminder: %w", err)
			}
		}

		return nil
	})

	return claimed, err
}

// enabledForStore reports whether the store sends the reminders, they are enabled by default
func (r *Reminder) enabledForStore(ctx context.Context, row *repo_blocked_transactions.ClaimRefundRemindersRow) bool {
	value, err := r.settings.GetStoreModelSetting(ctx, setting.AMLRefundNotification, &models.Store{ID: row.StoreID})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			r.logger.Errorw("failed to get store refund reminder setting", "error", err, "store_id", row.StoreID)
		}
		return true
	}

	return value == nil || value.Value != setting.FlagValueDisabled
}

// payFormURL returns nil when the payment form domain is not set
func (r *Reminder) payFormURL(ctx context.Context) *url.URL {
	value, err := r.settings.GetRootSetting(ctx, setting.MerchantPayFormDomain)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			r.logger.Errorw("failed to get payment form domain", "error", err)
		}
		return nil
	}
	if value == nil || value.Value == "" {
		return nil
	}

	payFormURL, err := url.Parse(value.Value)
	if err != nil {
		r.logger.Errorw("invalid payment form domain", "error", err)
		return nil
	}

	return payFormURL
}

func newReminderPayload(row *repo_blocked_transactions.ClaimRefundRemindersRow, payFormURL *url.URL, storageDays int32) *notify.AMLRefundNotificationData {
	reasons := make([]notify.DepositAMLBlockReason, 0, len(row.BlockReasons))
	for _, r := range row.BlockReasons {
		label, _ := providers.SignalCategoryLabel(r.RiskType)
		reasons = append(reasons, notify.DepositAMLBlockReason{
			RiskType:    r.RiskType,
			SignalLabel: label,
			Value:       r.Value.String(),
		})
	}

	var refundURL string
	if payFormURL != nil {
		refundURL = payFormURL.JoinPath("pay", "wallet", row.WalletID.String()).String()
	}

	return &notify.AMLRefundNotificationData{
		Email:                row.Email.String,
		Language:             row.Locale,
		UsdAmount:            "$" + row.AmountUsd.Decimal.RoundDown(2).String(),
		TokenSymbol:          row.CurrencyCode,
		Blockchain:           row.Blockchain.String(),
		BlockchainName:       strings.ToUpper(row.Blockchain.String()),
		PaymentDate:          row.PaymentDate.Time.Format(time.DateTime),
		Timezone:             "UTC",
		TransactionHash:      row.TxHash,
		RiskLevel:            row.RiskLevel,
		BlockReasons:         reasons,
		RefundURL:            refundURL,
		StorageDays:          strconv.Itoa(int(storageDays)),
		DaysLeft:             strconv.Itoa(int(row.DaysLeft)),
		BlockedTransactionID: row.ID.String(),
	}
}
