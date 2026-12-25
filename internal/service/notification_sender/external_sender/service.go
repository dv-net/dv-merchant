package external_sender

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/util"
	"github.com/dv-net/dv-merchant/pkg/notification_gateway"
)

const (
	emailChannel  = "email"
	defaultLocale = "en"
	refundURLKey  = "refund_url"
)

var (
	errUnknownNotificationType = errors.New("unknown notification type")
	errParametersNotObject     = errors.New("notification parameters must be an object")
	errTokenProviderMissing    = errors.New("cloud token provider is not configured")
	errTokenEmpty              = errors.New("cloud access token is empty")
	errDestinationEmpty        = errors.New("notification destination is empty")
	errGatewayMissing          = errors.New("notification gateway is not configured")
)

// CloudTokenProvider loads a cloud access token for installation mail.
type CloudTokenProvider interface {
	CloudAccessForMail(ctx context.Context) (string, error)
}

// Gateway posts one notification.
type Gateway interface {
	Send(ctx context.Context, accessToken string, req notification_gateway.Request) error
}

var _ Gateway = (*notification_gateway.Client)(nil)

// Service sends email notifications through the notification gateway.
type Service struct {
	gateway Gateway
	tokens  CloudTokenProvider
}

// New builds an external mail sender.
func New(gateway Gateway, tokens CloudTokenProvider) *Service {
	return &Service{
		gateway: gateway,
		tokens:  tokens,
	}
}

// Send posts one email notification. A gateway 401 is returned as an error and does not clear the cloud session.
func (svc *Service) Send(ctx context.Context, notification models.NotificationSendQueue) error {
	if !notification.Type.Valid() {
		return fmt.Errorf("%w: %s", errUnknownNotificationType, notification.Type)
	}
	if strings.TrimSpace(notification.Destination) == "" {
		return errDestinationEmpty
	}

	data, locale, err := parseParameters(notification.Parameters)
	if err != nil {
		return err
	}
	if notification.Type == models.NotificationTypeAMLRefund {
		// the refund link is only for the emails sent by our own SMTP
		delete(data, refundURLKey)
	}
	if svc.tokens == nil {
		return errTokenProviderMissing
	}

	token, err := svc.tokens.CloudAccessForMail(ctx)
	if err != nil {
		return fmt.Errorf("cloud access for mail: %w", err)
	}
	if strings.TrimSpace(token) == "" {
		return errTokenEmpty
	}
	if svc.gateway == nil {
		return errGatewayMissing
	}

	return svc.gateway.Send(ctx, token, notification_gateway.Request{
		ExternalID: notification.ID.String(),
		Channel:    emailChannel,
		To:         notification.Destination,
		Locale:     locale,
		Slug:       notification.Type.String(),
		Data:       data,
	})
}

func parseParameters(raw []byte) (map[string]any, string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, "", errParametersNotObject
	}

	var data map[string]any
	if err := json.Unmarshal(trimmed, &data); err != nil || data == nil {
		return nil, "", errParametersNotObject
	}
	return data, localeFromParameters(data), nil
}

func localeFromParameters(data map[string]any) string {
	for key, item := range data {
		if strings.EqualFold(key, "language") {
			text, _ := item.(string)
			return normalizeLocale(text)
		}
	}
	return defaultLocale
}

// normalizeLocale returns the two-letter base language the gateway expects.
// Wallet locales may be empty or carry a region ("en-US"); unusable values fall back to English.
func normalizeLocale(value string) string {
	base, _ := util.ParseLanguageTag(strings.TrimSpace(value)).Base()
	if locale := base.String(); len(locale) == 2 {
		return locale
	}
	return defaultLocale
}
