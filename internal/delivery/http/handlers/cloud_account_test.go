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
	"github.com/dv-net/dv-merchant/internal/service/processing"
	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestConfirmCloudAccountResponseOmitsTokens(t *testing.T) {
	const secret = "confirm-access-secret"
	stub := &cloudUserStub{confirmErr: nil}
	app := cloudTestApp(stub)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/confirm", strings.NewReader(`{"email":"owner@example.com","code":"123456"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotContains(t, string(body), secret)
	require.NotContains(t, string(body), "123456")
	require.Contains(t, string(body), `"message":"ok"`)
	require.Equal(t, "owner@example.com", stub.email)
	require.Equal(t, "123456", stub.code)
}

func TestConfirmCloudAccountInvalidCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "sentinel", err: user.ErrInvalidCloudCode},
		{name: "wrapped", err: fmt.Errorf("identity service status 422: %w", user.ErrInvalidCloudCode)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := cloudTestApp(&cloudUserStub{confirmErr: tt.err})

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/confirm", strings.NewReader(`{"email":"owner@example.com","code":"000000"}`))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
			require.Contains(t, string(body), "invalid or expired code")
			require.NotContains(t, string(body), "identity service")
		})
	}
}

func TestUnlinkCloudAccount(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		body   string
	}{
		{name: "ok", status: http.StatusOK, body: `"message":"ok"`},
		{name: "unavailable", err: user.ErrCloudUnavailable, status: http.StatusBadRequest, body: "cloud account is unavailable"},
		{name: "wrapped", err: fmt.Errorf("identity service status 502: %w", user.ErrCloudUnavailable), status: http.StatusBadRequest, body: "cloud account is unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := cloudTestApp(&cloudUserStub{unlinkErr: tt.err})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/unlink", nil)
			resp, err := app.Test(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tt.status, resp.StatusCode)
			require.Contains(t, string(body), tt.body)
			require.NotContains(t, string(body), "identity service")
		})
	}
}

func cloudTestApp(stub *cloudUserStub) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var apiErr *apierror.Errors
		if errors.As(err, &apiErr) && apiErr.HttpCode != 0 {
			return c.Status(apiErr.HttpCode).JSON(apiErr)
		}
		return c.Status(http.StatusInternalServerError).SendString(err.Error())
	}})
	handler := NewHandler(&service.Services{UserService: stub}, nil)
	app.Post("/confirm", func(c fiber.Ctx) error {
		c.Locals("user", &models.User{ID: uuid.New()})
		return handler.confirmCloudEmailCode(c)
	})
	app.Post("/unlink", func(c fiber.Ctx) error {
		c.Locals("user", &models.User{ID: uuid.New()})
		return handler.unlinkCloudAccount(c)
	})
	return app
}

type cloudUserStub struct {
	email      string
	code       string
	confirmErr error
	unlinkErr  error
}

func (s *cloudUserStub) ConfirmCloudEmailCode(_ context.Context, _ *models.User, email, code string) error {
	s.email = email
	s.code = code
	return s.confirmErr
}

func (s *cloudUserStub) RequestCloudEmailCode(context.Context, *models.User, string) error {
	return nil
}

func (s *cloudUserStub) UnlinkCloudAccount(context.Context, *models.User) error {
	return s.unlinkErr
}

func (s *cloudUserStub) SettingUpdate(context.Context, *models.User, user.SettingUpdateDTO) error {
	return nil
}

func (s *cloudUserStub) GenerateTgLink(context.Context, *models.User) (string, error) {
	return "", nil
}
func (s *cloudUserStub) InitTgInUnlink(context.Context, *models.User) error { return nil }
func (s *cloudUserStub) ConfirmTgUnlink(context.Context, *models.User, string) error {
	return nil
}

func (s *cloudUserStub) GetAllUsers(context.Context, int32) ([]*models.User, error) {
	return nil, nil
}

func (s *cloudUserStub) GetUserByID(context.Context, uuid.UUID) (*models.User, error) {
	return &models.User{}, nil
}

func (s *cloudUserStub) GetUserByEmail(context.Context, string) (*models.User, error) {
	return &models.User{}, nil
}

func (s *cloudUserStub) StoreUser(context.Context, *user.CreateUserDTO, ...repos.Option) (*user.RegisterUserDTO, error) {
	return &user.RegisterUserDTO{}, nil
}

func (s *cloudUserStub) UpdateUser(context.Context, *models.User, *user.UpdateUserDTO, ...repos.Option) (*models.User, error) {
	return &models.User{}, nil
}

func (s *cloudUserStub) RegisterUserInProcessing(context.Context, *models.User, string, ...repos.Option) (*processing.RegisterOwnerInfo, error) {
	return &processing.RegisterOwnerInfo{}, nil
}

func (s *cloudUserStub) RegisterGeneratedUserInProcessing(context.Context, *models.User, map[int]string, ...repos.Option) (*processing.RegisterOwnerInfo, error) {
	return &processing.RegisterOwnerInfo{}, nil
}
func (s *cloudUserStub) AcceptInvite(context.Context, string, string, string) error { return nil }
func (s *cloudUserStub) UpdateRate(context.Context, *models.User, models.RateSource, decimal.Decimal) error {
	return nil
}

func (s *cloudUserStub) InitOwnerRegistration(context.Context, *models.User) (string, error) {
	return "", nil
}

func (s *cloudUserStub) GetOwnerData(context.Context, *models.User) (user.OwnerData, error) {
	return user.OwnerData{}, nil
}

var _ user.IUser = (*cloudUserStub)(nil)
