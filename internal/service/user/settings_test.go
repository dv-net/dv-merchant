package user

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProcessRootSettingUpdateRequiresCloudForDVNet(t *testing.T) {
	now := time.Now()
	access := unsignedJWT(now.Add(time.Hour).Unix())
	dvNet := setting.NotificationSenderDVNet
	internal := setting.NotificationSenderInternal
	other := "enabled"

	tests := []struct {
		name      string
		setting   string
		value     string
		tokens    *memTokens
		wantWrite string
		wantErr   error
	}{
		{
			name:    "dv_net without cloud does not write",
			setting: setting.NotificationSender,
			value:   dvNet,
			tokens:  &memTokens{},
			wantErr: ErrCloudNotLinked,
		},
		{
			name:      "dv_net with cloud writes",
			setting:   setting.NotificationSender,
			value:     dvNet,
			tokens:    &memTokens{session: oauthSession{Access: access, Refresh: "refresh"}},
			wantWrite: setting.NotificationSender + "=" + dvNet,
		},
		{
			name:      "internal without cloud writes",
			setting:   setting.NotificationSender,
			value:     internal,
			tokens:    &memTokens{},
			wantWrite: setting.NotificationSender + "=" + internal,
		},
		{
			name:      "other setting without cloud writes",
			setting:   setting.RegistrationState,
			value:     other,
			tokens:    &memTokens{},
			wantWrite: setting.RegistrationState + "=" + other,
		},
		{
			name:    "cloud check error does not write",
			setting: setting.NotificationSender,
			value:   dvNet,
			tokens:  &memTokens{getErr: errors.New("db down")},
			wantErr: ErrCloudUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actor := &models.User{ID: uuid.New()}
			settings := &recordingSettings{}
			svc := testCloudService(&fakeIdentity{}, &memInstall{}, tt.tokens, &recordingAdmin{})
			svc.settingsService = settings
			svc.permissionService = roleStub{roles: map[string][]models.UserRole{
				actor.ID.String(): {models.UserRoleRoot},
			}}
			svc.clock = func() time.Time { return now }

			err := svc.processRootSettingUpdate(context.Background(), actor, tt.setting, &tt.value)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, settings.writes)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{tt.wantWrite}, settings.writes)
		})
	}
}

type recordingSettings struct {
	mapSettings
	writes []string
}

func (r *recordingSettings) SetRootSetting(_ context.Context, name, value string) (*models.Setting, error) {
	r.writes = append(r.writes, name+"="+value)
	return &models.Setting{Name: name, Value: value}, nil
}

var _ setting.ISettingService = (*recordingSettings)(nil)
