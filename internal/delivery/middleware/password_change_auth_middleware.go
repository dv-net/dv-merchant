package middleware

import (
	"strings"

	"github.com/dv-net/dv-merchant/internal/service/auth"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/dv-net/dv-merchant/internal/tools/hash"

	"github.com/gofiber/fiber/v3"
)

// PasswordChangeUserLocal is the fiber.Locals key of the user authenticated by a restricted password change token.
// It differs from "user", so handlers behind AuthMiddleware never see a restricted user.
const PasswordChangeUserLocal = "password_change_user"

// PasswordChangeAuthMiddleware accepts only the restricted token issued on login for an expired password.
func PasswordChangeAuthMiddleware(auth auth.IAuth) fiber.Handler {
	return func(c fiber.Ctx) error {
		tokenParts := strings.Split(c.Get("Authorization"), " ")
		if len(tokenParts) != 2 || tokenParts[0] != "Bearer" || tokenParts[1] == "" {
			return apierror.New().AddError(fiber.ErrUnauthorized).SetHttpCode(fiber.StatusUnauthorized)
		}

		usr, err := auth.GetUserByPasswordChangeToken(c.Context(), hash.SHA256(tokenParts[1]))
		if err != nil {
			return apierror.New().AddError(fiber.ErrUnauthorized).SetHttpCode(fiber.StatusUnauthorized)
		}

		c.Locals(PasswordChangeUserLocal, usr)
		return c.Next()
	}
}
