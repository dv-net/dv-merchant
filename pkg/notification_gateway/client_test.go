package notification_gateway

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/pkg/logger"
	mxlogger "github.com/dv-net/mx/logger"
	"github.com/stretchr/testify/require"
)

func TestSendUsesBearerOnly(t *testing.T) {
	const (
		token          = "tok-9f3c2a-gateway"
		bodySecret     = "body-secret-991"
		responseSecret = "response-secret-991"
	)

	var gotHeader http.Header
	var gotBody []byte
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Clone()
		gotPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		gotBody = body
		require.Equal(t, http.MethodPost, r.Method)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(responseSecret))
	}))
	t.Cleanup(server.Close)

	log := logger.New("test", mxlogger.Config{Level: "info"})
	client := New(server.URL+"/notifications", log, true)
	err := client.Send(t.Context(), token, Request{
		ExternalID: "queue-1",
		Channel:    "email",
		To:         "owner@example.com",
		Locale:     "en",
		Slug:       "user_verification",
		Data:       map[string]any{"code": bodySecret},
	})
	require.NoError(t, err)
	require.Equal(t, "/notifications/notifications", gotPath)
	require.Equal(t, "Bearer "+token, gotHeader.Get("Authorization"))
	require.Empty(t, gotHeader.Get("X-Sign"))
	require.Empty(t, gotHeader.Get("X-Client-ID"))
	require.Contains(t, string(gotBody), bodySecret)

	logged := logsText(t, log)
	require.NotContains(t, logged, token)
	require.NotContains(t, logged, "Authorization")
	require.NotContains(t, logged, bodySecret)
	require.NotContains(t, logged, responseSecret)
	require.Contains(t, logged, http.MethodPost)
	require.Contains(t, logged, server.URL+"/notifications/notifications")
	require.Contains(t, logged, "[notification-gateway]")
	require.NotContains(t, logged, "[DV-API]")
}

func TestSendRejectsGatewayErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{name: "client error", status: http.StatusUnprocessableEntity},
		{name: "server error", status: http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "Bearer tok-error", r.Header.Get("Authorization"))
				require.Empty(t, r.Header.Get("X-Sign"))
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte("gateway-failed"))
			}))
			t.Cleanup(server.Close)

			log := logger.New("test", mxlogger.Config{Level: "info"})
			client := New(server.URL, log, true)
			err := client.Send(t.Context(), "tok-error", Request{
				ExternalID: "queue-1",
				Channel:    "email",
				To:         "owner@example.com",
				Locale:     "en",
				Slug:       "user_verification",
				Data:       map[string]any{},
			})
			var failed *StatusError
			require.ErrorAs(t, err, &failed)
			require.Equal(t, tt.status, failed.Status)
			require.Equal(t, server.URL+sendPath, failed.URL)
			require.NotContains(t, err.Error(), "gateway-failed")
			require.NotContains(t, err.Error(), "tok-error")
			logged := logsText(t, log)
			require.NotContains(t, logged, "tok-error")
			require.NotContains(t, logged, "gateway-failed")
		})
	}
}

func TestSendNilDataMarshalsEmptyObject(t *testing.T) {
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		gotBody = body
		require.Equal(t, sendPath, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	client := New(server.URL, logger.New("test", mxlogger.Config{Level: "error"}), false)
	err := client.Send(t.Context(), "tok-nil-data", Request{
		ExternalID: "queue-1",
		Channel:    "email",
		To:         "owner@example.com",
		Locale:     "en",
		Slug:       "user_verification",
	})
	require.NoError(t, err)
	require.Contains(t, string(gotBody), `"data":{}`)
	require.NotContains(t, string(gotBody), `"data":null`)
}

func TestSendEmptyBaseURLSkipsHTTP(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	t.Cleanup(server.Close)

	client := New("  ", logger.New("test", mxlogger.Config{Level: "error"}), false)
	err := client.Send(t.Context(), "tok-unused", Request{})
	require.EqualError(t, err, "notification gateway base url is empty")
	require.False(t, called)
}

func logsText(t *testing.T, log logger.Logger) string {
	t.Helper()
	raw, err := json.Marshal(log.LastLogs())
	require.NoError(t, err)
	return string(raw)
}

func TestSendTimesOut(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	client := New(server.URL, logger.New("test", mxlogger.Config{Level: "error"}), false)
	require.Equal(t, requestTimeout, client.http.Timeout)
	client.http.Timeout = 50 * time.Millisecond

	err := client.Send(t.Context(), "token", Request{})
	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	require.True(t, netErr.Timeout())
}
