package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service"
	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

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
	app.Post("/unlink", func(c fiber.Ctx) error {
		c.Locals("user", &models.User{ID: uuid.New()})
		return handler.unlinkCloudAccount(c)
	})
	return app
}

// cloudUserStub implements only the methods used by the test; any other call panics.
type cloudUserStub struct {
	user.IUser
	unlinkErr error
}

func (s *cloudUserStub) UnlinkCloudAccount(context.Context, *models.User) error {
	return s.unlinkErr
}
