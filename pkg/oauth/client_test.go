package oauth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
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

func TestCurrentUserReadsProfile(t *testing.T) {
	const accountID = "22222222-2222-2222-2222-222222222222"
	telegram := "desk"

	tests := []struct {
		name     string
		body     string
		balance  string
		telegram *string
	}{
		{
			name:     "filled",
			body:     `{"success":true,"data":{"uuid":"` + accountID + `","balance":"12.50","telegram":"desk"}}`,
			balance:  "12.50",
			telegram: &telegram,
		},
		{
			name:    "empty",
			body:    `{"success":true,"data":{"uuid":"` + accountID + `","balance":"0","telegram":null}}`,
			balance: "0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodGet, r.Method)
				require.Equal(t, "/user", r.URL.Path)
				require.Equal(t, "Bearer access-token", r.Header.Get("Authorization"))
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)

			user, err := New(srv.URL, 0).CurrentUser(context.Background(), "access-token")
			require.NoError(t, err)
			require.Equal(t, uuid.MustParse(accountID), user.UUID)
			require.True(t, user.Balance.Equal(decimal.RequireFromString(tt.balance)))
			require.Equal(t, tt.telegram, user.Telegram)
		})
	}
}

func TestCurrentUserRejectsBadUUID(t *testing.T) {
	tests := []struct {
		name string
		uuid string
	}{
		{name: "empty", uuid: ""},
		{name: "malformed", uuid: "not-a-uuid"},
		{name: "nil", uuid: "00000000-0000-0000-0000-000000000000"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"success":true,"data":{"uuid":"` + tt.uuid + `"}}`))
			}))
			t.Cleanup(srv.Close)

			_, err := New(srv.URL, 0).CurrentUser(context.Background(), "access-token")
			require.Error(t, err)
			require.NotContains(t, err.Error(), "access-token")
		})
	}
}

func TestRevokeSessionDeletesOnlyThatSession(t *testing.T) {
	const sessionID = "33333333-3333-3333-3333-333333333333"
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, http.MethodDelete, r.Method)
		require.Equal(t, "/user/oauth-sessions/"+sessionID, r.URL.Path)
		require.Equal(t, "Bearer access-token", r.Header.Get("Authorization"))
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Empty(t, body)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	t.Cleanup(srv.Close)

	err := New(srv.URL, 0).RevokeSession(context.Background(), "access-token", sessionID)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
}

func TestRevokeSessionRejectsBadIDWithoutCalling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("identity must not be called")
	}))
	t.Cleanup(srv.Close)

	err := New(srv.URL, 0).RevokeSession(context.Background(), "access-token", "not-a-uuid")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "access-token")
}

func TestRevokeSessionUnauthorizedOmitsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"refresh_token":"do-not-keep"}`))
	}))
	t.Cleanup(srv.Close)

	err := New(srv.URL, 0).RevokeSession(context.Background(), "access-token", "33333333-3333-3333-3333-333333333333")
	var status *StatusError
	require.ErrorAs(t, err, &status)
	require.Equal(t, http.StatusUnauthorized, status.Status)
	require.NotContains(t, err.Error(), "access-token")
	require.NotContains(t, err.Error(), "do-not-keep")
}

func TestTopUpAddresses(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []TopUpAddress
	}{
		{
			name: "filled",
			body: `{"success":true,"data":[{"currency_id":"USDT.Tron","blockchain":"tron","address":"TAddress"}]}`,
			want: []TopUpAddress{{CurrencyID: "USDT.Tron", Blockchain: "tron", Address: "TAddress"}},
		},
		{
			name: "empty",
			body: `{"success":true,"data":[]}`,
			want: []TopUpAddress{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodGet, r.Method)
				require.Equal(t, "/user/top-up-addresses", r.URL.Path)
				require.Equal(t, "Bearer access-token", r.Header.Get("Authorization"))
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)

			got, err := New(srv.URL, 0).TopUpAddresses(context.Background(), "access-token")
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestTopUpAddressesRejectsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "do-not-keep", http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)

	_, err := New(srv.URL, 0).TopUpAddresses(context.Background(), "access-token")
	var status *StatusError
	require.ErrorAs(t, err, &status)
	require.Equal(t, http.StatusBadGateway, status.Status)
	require.NotContains(t, err.Error(), "do-not-keep")
	require.NotContains(t, err.Error(), "access-token")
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
