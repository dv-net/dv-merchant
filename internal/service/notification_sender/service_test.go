package notification_sender

import (
	"context"
	"errors"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/notify"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/settings"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/pkg/logger"
	mxlogger "github.com/dv-net/mx/logger"
	"github.com/stretchr/testify/require"
)

func TestSendKeepsTelegramOnInternalDriver(t *testing.T) {
	telegram := &recordingDriver{result: notify.SendResult{IsSuccess: true, Sender: "telegram"}}
	external := &recordingExternal{}
	settings := &senderSettings{value: setting.NotificationSenderDVNet}
	svc := New(logger.New("test", mxlogger.Config{Level: "error"}), map[models.DeliveryChannel]IInternalSender{
		models.TelegramDeliveryChannel: telegram,
	}, settings, external)

	result := svc.Send(context.Background(), models.NotificationSendQueue{
		Channel: models.TelegramDeliveryChannel,
		Type:    models.NotificationTypeUserVerification,
	})

	require.Equal(t, 1, telegram.calls)
	require.Equal(t, 0, external.calls)
	require.Equal(t, 0, settings.calls)
	require.True(t, result.IsSuccess)
	require.False(t, result.IsExternal)
	require.Equal(t, "telegram", result.Sender)
}

func TestSendEmailInternalSkipsExternal(t *testing.T) {
	email := &recordingDriver{result: notify.SendResult{IsSuccess: true, Sender: "smtp"}}
	external := &recordingExternal{}
	settings := &senderSettings{value: setting.NotificationSenderInternal}
	svc := New(logger.New("test", mxlogger.Config{Level: "error"}), map[models.DeliveryChannel]IInternalSender{
		models.EmailDeliveryChannel: email,
	}, settings, external)

	result := svc.Send(context.Background(), models.NotificationSendQueue{
		Channel: models.EmailDeliveryChannel,
		Type:    models.NotificationTypeUserVerification,
	})

	require.Equal(t, 1, email.calls)
	require.Equal(t, 0, external.calls)
	require.True(t, result.IsSuccess)
	require.False(t, result.IsExternal)
	require.Equal(t, "smtp", result.Sender)
}

func TestSendEmailDVNetStaysExternal(t *testing.T) {
	email := &recordingDriver{result: notify.SendResult{IsSuccess: true, Sender: "smtp"}}
	external := &recordingExternal{}
	settings := &senderSettings{value: setting.NotificationSenderDVNet}
	svc := New(logger.New("test", mxlogger.Config{Level: "error"}), map[models.DeliveryChannel]IInternalSender{
		models.EmailDeliveryChannel: email,
	}, settings, external)

	result := svc.Send(context.Background(), models.NotificationSendQueue{
		Channel: models.EmailDeliveryChannel,
		Type:    models.NotificationTypeUserVerification,
	})

	require.Equal(t, 0, email.calls)
	require.Equal(t, 1, external.calls)
	require.Equal(t, 1, settings.calls)
	require.True(t, result.IsExternal)
	require.True(t, result.IsSuccess)
}

func TestSendEmailDVNetFailureKeepsQueueResult(t *testing.T) {
	external := &recordingExternal{err: errors.New("gateway down")}
	settings := &senderSettings{value: setting.NotificationSenderDVNet}
	svc := New(logger.New("test", mxlogger.Config{Level: "error"}), map[models.DeliveryChannel]IInternalSender{
		models.EmailDeliveryChannel: &recordingDriver{},
	}, settings, external)

	result := svc.Send(context.Background(), models.NotificationSendQueue{
		Channel: models.EmailDeliveryChannel,
		Type:    models.NotificationTypeUserVerification,
	})

	require.Equal(t, 1, external.calls)
	require.True(t, result.IsExternal)
	require.False(t, result.IsSuccess)
}

type recordingDriver struct {
	calls  int
	result notify.SendResult
}

func (d *recordingDriver) Send(context.Context, models.NotificationType, string, []byte) (notify.SendResult, error) {
	d.calls++
	return d.result, nil
}

type recordingExternal struct {
	calls int
	err   error
}

func (e *recordingExternal) Send(context.Context, models.NotificationSendQueue) error {
	e.calls++
	return e.err
}

type senderSettings struct {
	value string
	calls int
}

func (s *senderSettings) GetRootSetting(context.Context, string) (*models.Setting, error) {
	s.calls++
	return &models.Setting{Value: s.value}, nil
}

func (s *senderSettings) SetRootSetting(context.Context, string, string) (*models.Setting, error) {
	return &models.Setting{}, nil
}

func (s *senderSettings) GetRootSettings(context.Context) ([]*models.Setting, error) {
	return nil, nil
}

func (s *senderSettings) GetRootSettingsByNames(context.Context, []string) ([]*models.Setting, error) {
	return nil, nil
}

func (s *senderSettings) GetRootSettingsList(context.Context) ([]setting.Dto, error) {
	return nil, nil
}
func (s *senderSettings) RemoveRootSetting(context.Context, string) error { return nil }
func (s *senderSettings) GetMailerSettings(context.Context) (*settings.MailerSettings, error) {
	return &settings.MailerSettings{}, nil
}

func (s *senderSettings) GetModelSetting(context.Context, string, setting.IModelSetting) (*models.Setting, error) {
	return &models.Setting{}, nil
}

func (s *senderSettings) SetModelSetting(context.Context, setting.UpdateDTO, ...repos.Option) error {
	return nil
}

func (s *senderSettings) GetAvailableModelSettings(context.Context, setting.IModelSetting) ([]setting.Dto, error) {
	return nil, nil
}
func (s *senderSettings) RemoveSetting(context.Context, *models.User, string) error { return nil }
func (s *senderSettings) GetStoreModelSetting(context.Context, string, setting.IModelSetting) (*models.Setting, error) {
	return &models.Setting{}, nil
}

func (s *senderSettings) SetStoreModelSetting(context.Context, setting.UpdateDTO, ...repos.Option) error {
	return nil
}

func (s *senderSettings) GetAvailableStoreModelSettings(context.Context, setting.IModelSetting) ([]setting.Dto, error) {
	return nil, nil
}

func (s *senderSettings) RemoveStoreModelSetting(context.Context, *models.Store, string) error {
	return nil
}
func (s *senderSettings) Is2faRequired(string) bool { return false }

var _ setting.ISettingService = (*senderSettings)(nil)
