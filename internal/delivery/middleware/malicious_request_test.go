package middleware

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/security/maliciousrequest"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/dv-net/dv-merchant/pkg/key_value"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

func TestMaliciousRequestMiddleware(t *testing.T) {
	t.Parallel()
	kv := key_value.NewInMemory()
	app := newFilterApp(kv)

	benign, err := app.Test(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/missing", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer benign.Body.Close()
	if benign.StatusCode != http.StatusNotFound {
		t.Fatalf("benign status %d", benign.StatusCode)
	}
	keys, err := kv.Keys(context.Background(), "*")
	if err != nil || len(keys) != 0 {
		t.Fatalf("benign keys %v err %v", keys, err)
	}

	malicious, err := app.Test(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/missing?q=%3Cscript%3Ealert(1)%3C/script%3E", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer malicious.Body.Close()
	body, err := io.ReadAll(malicious.Body)
	if err != nil {
		t.Fatal(err)
	}
	if malicious.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d body %s", malicious.StatusCode, body)
	}
	if strings.Contains(string(body), "xss_script") || !strings.Contains(string(body), "Forbidden") {
		t.Fatalf("body %s", body)
	}
	keys, err = kv.Keys(context.Background(), "*")
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v err %v", keys, err)
	}

	ping, err := app.Test(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/ping?q=%3Cscript%3E", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer ping.Body.Close()
	if ping.StatusCode != http.StatusNotFound {
		t.Fatalf("ping status %d", ping.StatusCode)
	}
	keys, err = kv.Keys(context.Background(), "*")
	if err != nil || len(keys) != 1 {
		t.Fatalf("ping changed bans: %v err %v", keys, err)
	}
}

func TestSensitiveFilePath(t *testing.T) {
	t.Parallel()
	kv := key_value.NewInMemory()
	app := newFilterApp(kv)

	sensitive, err := app.Test(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/etc/passwd", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer sensitive.Body.Close()
	if sensitive.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d", sensitive.StatusCode)
	}
	keys, err := kv.Keys(context.Background(), "*")
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v err %v", keys, err)
	}
}

func newFilterApp(kv key_value.IKeyValue) *fiber.App {
	guard := &maliciousrequest.Guard{
		Detector: maliciousrequest.NewDetector(),
		Bans:     maliciousrequest.NewBanStore(kv, "dv-merchant"),
		Paths:    maliciousrequest.NewPathExclusions([]string{"/ping"}),
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var ae *apierror.Errors
		if errors.As(err, &ae) && ae.HttpCode != 0 {
			return c.Status(ae.HttpCode).JSON(ae)
		}
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}})
	app.Use(MaliciousRequest(guard, fakeSessions{}))
	app.All("/*", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusNotFound)
	})
	return app
}

type fakeSessions struct{}

func (fakeSessions) GetUserByToken(context.Context, string) (*models.User, error) {
	return nil, errors.New("not found")
}

func (fakeSessions) RevokeUserSessions(context.Context, uuid.UUID) error {
	return nil
}
