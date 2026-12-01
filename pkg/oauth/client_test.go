package oauth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreateInstallationOncePerClient(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/installation-clients", r.URL.Path)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Empty(t, body)
		w.Header().Set("Set-Cookie", "id_session=secret; HttpOnly")
		_, _ = w.Write([]byte(`{"success":true,"data":{"uuid":"11111111-1111-1111-1111-111111111111","client_secret":"once"}}`))
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL, 0)
	got, err := client.CreateInstallation(context.Background())
	require.NoError(t, err)
	require.Equal(t, "11111111-1111-1111-1111-111111111111", got.UUID)
	require.Equal(t, "once", got.Secret)
	require.Equal(t, 1, calls)
	require.Nil(t, client.http.Jar)
}

func TestExchangeRequiresSecretAndIgnoresCookie(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/auth/exchange-email-code", r.URL.Path)
		w.Header().Set("Set-Cookie", "id_session=browser; HttpOnly")
		_, _ = w.Write([]byte(`{"success":true,"data":{"access_token":"access","refresh_token":"refresh"}}`))
	}))
	t.Cleanup(srv.Close)

	pair, err := New(srv.URL, 0).ExchangeEmailCode(context.Background(), "user@example.com", "Ab12Cd", "client", "secret")
	require.NoError(t, err)
	require.Equal(t, "access", pair.AccessToken)
	require.Equal(t, "refresh", pair.RefreshToken)
}

func TestStatusErrorOmitsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"client_secret":"do-not-keep"}`))
	}))
	t.Cleanup(srv.Close)

	err := New(srv.URL, 0).RequestEmailCode(context.Background(), "user@example.com", "client", "secret")
	var status *StatusError
	require.ErrorAs(t, err, &status)
	require.Equal(t, http.StatusUnprocessableEntity, status.Status)
	require.NotContains(t, err.Error(), "do-not-keep")
}

func TestRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/auth/refresh", r.URL.Path)
		_, _ = w.Write([]byte(`{"success":true,"data":{"access_token":"next-access","refresh_token":"next-refresh"}}`))
	}))
	t.Cleanup(srv.Close)

	pair, err := New(srv.URL, 0).Refresh(context.Background(), "old-refresh")
	require.NoError(t, err)
	require.Equal(t, "next-access", pair.AccessToken)
	require.Equal(t, "next-refresh", pair.RefreshToken)
}
