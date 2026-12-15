package processing

import (
	"context"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	mxlogger "github.com/dv-net/mx/logger"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/interceptors"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/pkg/logger"
)

// rootSettingsStub keeps root settings in memory; the rest of ISettingService is not used.
type rootSettingsStub struct {
	setting.ISettingService
	m map[string]string
}

func (s *rootSettingsStub) GetRootSetting(_ context.Context, name string) (*models.Setting, error) {
	v, ok := s.m[name]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return &models.Setting{Name: name, Value: v}, nil
}

func (s *rootSettingsStub) GetRootSettings(context.Context) ([]*models.Setting, error) {
	res := make([]*models.Setting, 0, len(s.m))
	for name, v := range s.m {
		res = append(res, &models.Setting{Name: name, Value: v})
	}
	return res, nil
}

func (s *rootSettingsStub) SetRootSetting(_ context.Context, name, value string) (*models.Setting, error) {
	s.m[name] = value
	return &models.Setting{Name: name, Value: value}, nil
}

// TestE2EOwnerCreation runs the owner creation of the root user against a real dv-processing
// connected to dv-signer: DV_PROCESSING_E2E_URL and the credentials of a processing client
// (DV_PROCESSING_E2E_CLIENT_ID, DV_PROCESSING_E2E_CLIENT_KEY).
func TestE2EOwnerCreation(t *testing.T) {
	url := os.Getenv("DV_PROCESSING_E2E_URL")
	if url == "" {
		t.Skip("DV_PROCESSING_E2E_URL is not set")
	}
	ctx := context.Background()
	settings := &rootSettingsStub{m: map[string]string{
		setting.ProcessingURL:       url,
		setting.ProcessingClientID:  os.Getenv("DV_PROCESSING_E2E_CLIENT_ID"),
		setting.ProcessingClientKey: os.Getenv("DV_PROCESSING_E2E_CLIENT_KEY"),
	}}
	svc := &Service{log: logger.New("test", mxlogger.Config{Level: "fatal"}), settingService: settings}
	svc.processingService = NewProcessing(url, connect.WithInterceptors(interceptors.NewSignInterceptor(settings)))
	svc.initialized.Store(true)

	user := uuid.New()
	m, err := svc.GenerateOwnerMnemonic(ctx, user, user.String())
	require.NoError(t, err)
	require.Len(t, m.Words, 24)
	require.Len(t, m.CheckPositions, ownerCheckWords)
	require.Len(t, settings.m[setting.SignerIdentityPublicKey], 64, "pinned on first use")
	require.NotEmpty(t, m.IdentityFingerprint)

	words := func(wrong bool) map[int]string {
		w := map[int]string{}
		for _, p := range m.CheckPositions {
			w[p] = strings.ToUpper(m.Words[p-1])
		}
		if wrong {
			w[m.CheckPositions[0]] = "zzzz"
		}
		return w
	}

	_, err = svc.RegisterGeneratedOwner(ctx, user, words(true))
	require.ErrorIs(t, err, ErrOwnerCheckWords)
	_, err = svc.RegisterGeneratedOwner(ctx, uuid.New(), words(false))
	require.ErrorIs(t, err, ErrOwnerDraftNotFound)

	info, err := svc.RegisterGeneratedOwner(ctx, user, words(false))
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, info.OwnerID)

	_, err = svc.RegisterGeneratedOwner(ctx, user, words(false))
	require.ErrorIs(t, err, ErrOwnerDraftNotFound, "the draft is used once")

	t.Run("a mnemonic the user brought", func(t *testing.T) {
		other := uuid.New()
		info, err := svc.CreateOwner(ctx, other.String(), strings.Repeat("abandon ", 11)+"about")
		require.NoError(t, err)
		require.NotEqual(t, uuid.Nil, info.OwnerID)
	})

	t.Run("another dv-signer identity is refused", func(t *testing.T) {
		pinned := settings.m[setting.SignerIdentityPublicKey]
		settings.m[setting.SignerIdentityPublicKey] = strings.Repeat("ab", 32)
		defer func() { settings.m[setting.SignerIdentityPublicKey] = pinned }()
		_, err := svc.GenerateOwnerMnemonic(ctx, uuid.New(), uuid.NewString())
		require.ErrorIs(t, err, ErrSignerIdentityChanged)
	})
}
