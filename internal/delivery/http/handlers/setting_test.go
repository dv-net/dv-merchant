package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service"
	"github.com/dv-net/dv-merchant/internal/service/system"
	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCreateOrUpdateRootSettingCloudNotLinked(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
		hidden      string
	}{
		{
			name:        "sentinel",
			err:         user.ErrCloudNotLinked,
			wantStatus:  http.StatusBadRequest,
			wantMessage: user.ErrCloudNotLinked.Error(),
			hidden:      "failed setting update",
		},
		{
			name:        "wrapped",
			err:         fmt.Errorf("cloud refresh: %w", user.ErrCloudNotLinked),
			wantStatus:  http.StatusBadRequest,
			wantMessage: user.ErrCloudNotLinked.Error(),
			hidden:      "cloud refresh",
		},
		{
			name:        "other error stays generic",
			err:         errors.New("sql exploded"),
			wantStatus:  http.StatusBadRequest,
			wantMessage: "failed setting update",
			hidden:      "sql exploded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := rootSettingTestApp(&settingUserStub{settingErr: tt.err})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/root-setting", strings.NewReader(`{"name":"notification_sender","value":"dv_net"}`))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tt.wantStatus, resp.StatusCode)
			require.Contains(t, string(body), tt.wantMessage)
			require.NotContains(t, string(body), tt.hidden)
		})
	}
}

func rootSettingTestApp(stub *settingUserStub) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var apiErr *apierror.Errors
		if errors.As(err, &apiErr) && apiErr.HttpCode != 0 {
			return c.Status(apiErr.HttpCode).JSON(apiErr)
		}
		return c.Status(http.StatusInternalServerError).SendString(err.Error())
	}})
	handler := NewHandler(&service.Services{
		UserService:   stub,
		SystemService: profileStub{},
	}, nil)
	app.Post("/root-setting", func(c fiber.Ctx) error {
		c.Locals("user", &models.User{ID: uuid.New()})
		return handler.createOrUpdateRootSetting(c)
	})
	return app
}

// settingUserStub implements only SettingUpdate; any other call panics on the nil interface.
type settingUserStub struct {
	user.IUser
	settingErr error
}

func (s *settingUserStub) SettingUpdate(context.Context, *models.User, user.SettingUpdateDTO) error {
	return s.settingErr
}

type profileStub struct{}

func (profileStub) GetInfo(context.Context) (*models.SystemInfo, error) {
	return &models.SystemInfo{}, nil
}
func (profileStub) GetAppVersion(context.Context) (string, string) { return "", "" }
func (profileStub) GetIP(context.Context) (string, error)          { return "", nil }
func (profileStub) GetProfile(context.Context) models.AppProfile {
	return models.AppProfileProd
}
func (profileStub) RunHeartbeatLoop(context.Context) {}

var _ system.ISystemService = profileStub{}
