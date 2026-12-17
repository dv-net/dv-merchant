package middleware

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/security/maliciousrequest"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/dv-net/dv-merchant/internal/tools/hash"

	"github.com/goccy/go-json"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

const authorizationScheme = "Bearer"

type userLookup interface {
	GetUserByToken(ctx context.Context, hashedToken string) (*models.User, error)
	RevokeUserSessions(ctx context.Context, userID uuid.UUID) error
}

func MaliciousRequest(guard *maliciousrequest.Guard, sessions userLookup) fiber.Handler {
	if sessions != nil && guard.Revoke == nil {
		guard.Revoke = func(ctx context.Context, userID string) error {
			id, err := uuid.Parse(userID)
			if err != nil {
				return fmt.Errorf("user id: %w", err)
			}
			return sessions.RevokeUserSessions(ctx, id)
		}
	}

	return func(c fiber.Ctx) error {
		userID := ""
		if sessions != nil {
			if user := authenticatedUser(userQuery{
				ctx:      c.Context(),
				header:   c.Get(fiber.HeaderAuthorization),
				sessions: sessions,
			}); user != nil {
				userID = user.ID.String()
			}
		}

		blocked, err := guard.Blocks(maliciousrequest.Input{
			Ctx:       c.Context(),
			Method:    c.Method(),
			Path:      string(c.Request().URI().Path()),
			Query:     string(c.Request().URI().QueryString()),
			Body:      requestBody(c),
			UserAgent: c.Get(fiber.HeaderUserAgent),
			IP:        c.IP(),
			UserID:    userID,
		})
		if err != nil {
			return err
		}
		if !blocked {
			return c.Next()
		}
		return apierror.New().AddError(errors.New("Forbidden")).SetHttpCode(fiber.StatusForbidden)
	}
}

type userQuery struct {
	ctx      context.Context
	header   string
	sessions userLookup
}

func authenticatedUser(q userQuery) *models.User {
	if q.header == "" {
		return nil
	}
	parts := strings.Split(q.header, " ")
	if len(parts) != 2 || parts[0] != authorizationScheme || parts[1] == "" {
		return nil
	}
	user, err := q.sessions.GetUserByToken(q.ctx, hash.SHA256(parts[1]))
	if err != nil || user == nil {
		return nil
	}
	return user
}

func requestBody(c fiber.Ctx) any {
	contentType := strings.ToLower(c.Get(fiber.HeaderContentType))
	if strings.Contains(contentType, "/json") || strings.Contains(contentType, "+json") {
		if len(c.Body()) == 0 {
			return nil
		}
		var payload any
		if err := json.Unmarshal(c.Body(), &payload); err != nil {
			return nil
		}
		return payload
	}
	if strings.Contains(contentType, "multipart/form-data") {
		form, err := c.MultipartForm()
		if err != nil || form == nil {
			return nil
		}
		return form.Value
	}
	args := c.Request().PostArgs()
	if args.Len() == 0 {
		return nil
	}
	values := make(map[string]string, args.Len())
	for key, value := range args.All() {
		values[string(key)] = string(value)
	}
	return values
}
