package webhook_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	mxlogger "github.com/dv-net/mx/logger"
	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/internal/config"
	"github.com/dv-net/dv-merchant/internal/service/webhook"
	"github.com/dv-net/dv-merchant/pkg/logger"
)

func TestSendWebhookLimitsResponse(t *testing.T) {
	const maxResponse = 64 << 10

	tests := []struct {
		name       string
		body       string
		wantStatus string
		wantFull   bool
	}{
		{"small response", `{"success":true}`, webhook.WebhookSendStatusSuccess, true},
		// the 2-byte characters start at an odd offset, so the limit cuts one of them
		{"oversized response", `{"a":"` + "x" + strings.Repeat("я", maxResponse) + `","success":true}`, webhook.WebhookSendStatusFailed, false},
		{"oversized response, success first", `{"success":true,"a":"` + strings.Repeat("a", maxResponse) + `"}`, webhook.WebhookSendStatusSuccess, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			svc := webhook.New(config.WebHook{AllowPrivateNetworks: true}, nil, logger.New("test", mxlogger.Config{Level: "fatal"}))
			res, err := svc.SendWebhook(t.Context(), srv.URL, []byte(`{}`), "sign")
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, res.ResponseStatusCode)
			require.Equal(t, tt.wantStatus, res.Status)
			require.LessOrEqual(t, len(res.Response), maxResponse)
			require.True(t, utf8.ValidString(res.Response))
			require.Equal(t, tt.wantFull, res.Response == tt.body)
		})
	}
}
