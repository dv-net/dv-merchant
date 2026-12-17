package external_sender

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/pkg/notification_gateway"
)

const emailChannel = "email"

var (
	errUnknownNotificationType = errors.New("unknown notification type")
	errParametersNotObject     = errors.New("notification parameters must be an object")
	errLocaleMissing           = errors.New("notification locale is missing")
	errLocaleInvalid           = errors.New("notification locale is invalid")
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

	locale, err := localeFromParameters(data)
	if err != nil {
		return nil, "", err
	}
	return data, locale, nil
}

func localeFromParameters(data map[string]any) (string, error) {
	var value any
	found := false
	for key, item := range data {
		if !strings.EqualFold(key, "language") {
			continue
		}
		value = item
		found = true
		break
	}
	if !found || value == nil {
		return "", errLocaleMissing
	}

	text, ok := value.(string)
	if !ok {
		return "", errLocaleInvalid
	}
	return normalizeLocale(text)
}

func normalizeLocale(value string) (string, error) {
	locale := strings.ToLower(strings.TrimSpace(value))
	if len(locale) != 2 || locale[0] < 'a' || locale[0] > 'z' || locale[1] < 'a' || locale[1] > 'z' {
		return "", errLocaleInvalid
	}
	return locale, nil
}
