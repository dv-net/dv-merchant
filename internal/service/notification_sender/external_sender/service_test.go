package external_sender

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/dv-net/dv-merchant/pkg/notification_gateway"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	mailToken       = "mail-token-991"
	mailDestination = "owner@example.com"
)

func TestSendPostsEveryNotificationType(t *testing.T) {
	types := allNotificationTypes()
	require.Len(t, types, 18)

	for _, typ := range types {
		t.Run(typ.String(), func(t *testing.T) {
			queueID := uuid.New()
			params := map[string]any{"Language": "EN"}
			if typ == models.NotificationTypeUserEmailReset {
				params["new_email"] = "next@example.com"
			}
			encoded, err := json.Marshal(params)
			require.NoError(t, err)

			gateway := &fakeGateway{}
			svc := New(gateway, &tokenProvider{token: mailToken})
			err = svc.Send(t.Context(), models.NotificationSendQueue{
				ID:          queueID,
				Destination: mailDestination,
				Type:        typ,
				Parameters:  encoded,
				Channel:     models.EmailDeliveryChannel,
			})
			require.NoError(t, err)
			require.Equal(t, 1, gateway.calls)
			require.Equal(t, mailToken, gateway.token)
			require.Equal(t, queueID.String(), gateway.req.ExternalID)
			require.Equal(t, emailChannel, gateway.req.Channel)
			require.Equal(t, mailDestination, gateway.req.To)
			require.Equal(t, "en", gateway.req.Locale)
			require.Equal(t, typ.String(), gateway.req.Slug)
			require.NotNil(t, gateway.req.Data)
			if typ == models.NotificationTypeUserEmailReset {
				require.Equal(t, "next@example.com", gateway.req.Data["new_email"])
			}
		})
	}
}

func TestSendDoesNotCallGateway(t *testing.T) {
	validParams := []byte(`{"language":"en"}`)
	tests := []struct {
		name           string
		typ            models.NotificationType
		params         []byte
		destination    string
		setDestination bool
		provider       *tokenProvider
		omitProvider   bool
		omitGateway    bool
		want           error
		wantCalls      int
	}{
		{
			name:      "unknown type",
			typ:       "not_a_notification",
			params:    validParams,
			provider:  &tokenProvider{token: mailToken},
			want:      errUnknownNotificationType,
			wantCalls: 0,
		},
		{
			name:           "empty destination",
			typ:            models.NotificationTypeUserVerification,
			params:         validParams,
			setDestination: true,
			provider:       &tokenProvider{token: mailToken},
			want:           errDestinationEmpty,
			wantCalls:      0,
		},
		{
			name:           "blank destination",
			typ:            models.NotificationTypeUserVerification,
			params:         validParams,
			destination:    "   ",
			setDestination: true,
			provider:       &tokenProvider{token: mailToken},
			want:           errDestinationEmpty,
			wantCalls:      0,
		},
		{
			name:         "missing token provider",
			typ:          models.NotificationTypeUserVerification,
			params:       validParams,
			omitProvider: true,
			want:         errTokenProviderMissing,
		},
		{
			name:      "cloud not linked",
			typ:       models.NotificationTypeUserVerification,
			params:    validParams,
			provider:  &tokenProvider{err: user.ErrCloudNotLinked},
			want:      user.ErrCloudNotLinked,
			wantCalls: 1,
		},
		{
			name:      "empty token",
			typ:       models.NotificationTypeUserVerification,
			params:    validParams,
			provider:  &tokenProvider{token: "  "},
			want:      errTokenEmpty,
			wantCalls: 1,
		},
		{
			name:        "missing gateway",
			typ:         models.NotificationTypeUserVerification,
			params:      validParams,
			provider:    &tokenProvider{token: mailToken},
			omitGateway: true,
			want:        errGatewayMissing,
			wantCalls:   1,
		},
		{
			name:      "parameters not object",
			typ:       models.NotificationTypeUserVerification,
			params:    []byte(`["en"]`),
			provider:  &tokenProvider{token: mailToken},
			want:      errParametersNotObject,
			wantCalls: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gateway := &fakeGateway{}
			var senderGateway Gateway = gateway
			if tt.omitGateway {
				senderGateway = nil
			}
			var tokens CloudTokenProvider
			if !tt.omitProvider {
				tokens = tt.provider
			}
			svc := New(senderGateway, tokens)

			destination := mailDestination
			if tt.setDestination {
				destination = tt.destination
			}
			err := svc.Send(t.Context(), models.NotificationSendQueue{
				ID:          uuid.New(),
				Destination: destination,
				Type:        tt.typ,
				Parameters:  tt.params,
			})
			require.ErrorIs(t, err, tt.want)
			require.Equal(t, 0, gateway.calls)
			if tt.provider != nil {
				require.Equal(t, tt.wantCalls, tt.provider.calls)
			}
		})
	}
}

func TestSendLocale(t *testing.T) {
	tests := []struct {
		name   string
		params string
		want   string
	}{
		{name: "base language", params: `{"language":"ru"}`, want: "ru"},
		{name: "region", params: `{"language":"pt-BR"}`, want: "pt"},
		{name: "script", params: `{"language":"zh-Hans"}`, want: "zh"},
		{name: "empty", params: `{"language":""}`, want: "en"},
		{name: "missing", params: `{"code":"1"}`, want: "en"},
		{name: "null", params: `{"language":null}`, want: "en"},
		{name: "unknown", params: `{"language":"english"}`, want: "en"},
		{name: "three letters", params: `{"language":"fil"}`, want: "en"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gateway := &fakeGateway{}
			err := New(gateway, &tokenProvider{token: mailToken}).Send(t.Context(), models.NotificationSendQueue{
				ID:          uuid.New(),
				Destination: mailDestination,
				Type:        models.NotificationTypeUserCryptoReceipt,
				Parameters:  []byte(tt.params),
			})
			require.NoError(t, err)
			require.Equal(t, 1, gateway.calls)
			require.Equal(t, tt.want, gateway.req.Locale)
		})
	}
}

func TestSendReturnsGatewayError(t *testing.T) {
	gateway := &fakeGateway{err: &notification_gateway.StatusError{Status: 401, URL: "https://gw.example/notifications"}}
	provider := &tokenProvider{token: mailToken}
	svc := New(gateway, provider)

	err := svc.Send(t.Context(), models.NotificationSendQueue{
		ID:          uuid.New(),
		Destination: mailDestination,
		Type:        models.NotificationTypeUserVerification,
		Parameters:  []byte(`{"language":"en"}`),
	})
	require.ErrorAs(t, err, new(*notification_gateway.StatusError))
	require.Equal(t, 1, provider.calls)
	require.Equal(t, 1, gateway.calls)
	require.NotContains(t, err.Error(), mailToken)
}

func TestSendDropsAMLRefundURL(t *testing.T) {
	gateway := &fakeGateway{}
	svc := New(gateway, &tokenProvider{token: mailToken})

	require.NoError(t, svc.Send(t.Context(), models.NotificationSendQueue{
		ID:          uuid.New(),
		Type:        models.NotificationTypeAMLRefund,
		Destination: mailDestination,
		Parameters:  []byte(`{"language":"ru","days_left":"84","refund_url":"https://pay.example.com/pay/wallet/1"}`),
	}))
	require.NotContains(t, gateway.req.Data, "refund_url")
	require.Equal(t, "84", gateway.req.Data["days_left"])
}

func allNotificationTypes() []models.NotificationType {
	return []models.NotificationType{
		models.NotificationTypeUserVerification,
		models.NotificationTypeUserRegistration,
		models.NotificationTypeUserPasswordChanged,
		models.NotificationTypeUserForgotPassword,
		models.NotificationTypeTwoFactorAuthentication,
		models.NotificationTypeExternalWalletRequested,
		models.NotificationTypeUserInvite,
		models.NotificationTypeUserEmailReset,
		models.NotificationTypeUserEmailChange,
		models.NotificationTypeUserAccessKeyChanged,
		models.NotificationTypeUserAuthorizationFromNewDevice,
		models.NotificationTypeUserRemindVerification,
		models.NotificationTypeUserUpdateSetting,
		models.NotificationTypeUserTestEmail,
		models.NotificationTypeUserCryptoReceipt,
		models.NotificationTypeRefundVerificationCode,
		models.NotificationTypeDepositAMLBlocked,
		models.NotificationTypeAMLRefund,
	}
}

type tokenProvider struct {
	token string
	err   error
	calls int
}

func (p *tokenProvider) CloudAccessForMail(context.Context) (string, error) {
	p.calls++
	return p.token, p.err
}

type fakeGateway struct {
	err   error
	calls int
	token string
	req   notification_gateway.Request
}

func (f *fakeGateway) Send(_ context.Context, accessToken string, req notification_gateway.Request) error {
	f.calls++
	f.token = accessToken
	f.req = req
	return f.err
}
