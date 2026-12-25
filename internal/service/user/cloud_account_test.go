package user

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/settings"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	adminrequests "github.com/dv-net/dv-merchant/pkg/admin_gateway/requests"
	adminresponses "github.com/dv-net/dv-merchant/pkg/admin_gateway/responses"
	"github.com/dv-net/dv-merchant/pkg/logger"
	"github.com/dv-net/dv-merchant/pkg/oauth"
	mxlogger "github.com/dv-net/mx/logger"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestRequestCodeSkipsInstallationWhenClientExists(t *testing.T) {
	identity := &fakeIdentity{}
	install := &memInstall{uuid: "stored-client", secret: "stored-secret", uuidRow: true, secretRow: true}
	svc := testCloudService(identity, install, &memTokens{}, &recordingAdmin{})

	err := svc.RequestCloudEmailCode(context.Background(), &models.User{}, "Owner <owner@example.com>")
	require.NoError(t, err)
	require.Equal(t, 0, identity.createCalls)
	require.Equal(t, 1, identity.requestCalls)
	require.Equal(t, "owner@example.com", identity.lastEmail)
	require.Equal(t, "stored-client", identity.lastClient)
	require.Equal(t, "stored-secret", identity.lastSecret)
}

func TestRequestCodeCreatesInstallationOnce(t *testing.T) {
	identity := &fakeIdentity{}
	install := &memInstall{}
	svc := testCloudService(identity, install, &memTokens{}, &recordingAdmin{})

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- svc.RequestCloudEmailCode(context.Background(), &models.User{}, "owner@example.com")
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	require.Equal(t, 1, identity.createCalls)
	require.Equal(t, 2, identity.requestCalls)
	require.Equal(t, 1, install.saves)
	require.Equal(t, "issued-client", install.uuid)
	require.Equal(t, "issued-secret", install.secret)
}

func TestRequestCodeDoesNotCreateWhenInstallationIsIncomplete(t *testing.T) {
	identity := &fakeIdentity{}
	install := &memInstall{uuid: "stored-client", uuidRow: true}
	svc := testCloudService(identity, install, &memTokens{}, &recordingAdmin{})

	err := svc.RequestCloudEmailCode(context.Background(), &models.User{}, "owner@example.com")
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Equal(t, 0, identity.createCalls)
	require.Equal(t, 0, identity.requestCalls)
}

func TestRequestCodeFailureStaysGeneric(t *testing.T) {
	identity := &fakeIdentity{requestStatus: http.StatusUnprocessableEntity}
	install := &memInstall{uuid: "stored-client", secret: "stored-secret", uuidRow: true, secretRow: true}
	svc := testCloudService(identity, install, &memTokens{}, &recordingAdmin{})

	err := svc.RequestCloudEmailCode(context.Background(), &models.User{}, "owner@example.com")
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.NotErrorIs(t, err, ErrInvalidCloudCode)
	require.NotContains(t, err.Error(), "client_secret")
}

func TestConfirmStoresTokensAndReturnsNone(t *testing.T) {
	identity := &fakeIdentity{exchange: oauth.TokenPair{AccessToken: "access-secret", RefreshToken: "refresh-secret"}}
	install := &memInstall{uuid: "stored-client", secret: "stored-secret", uuidRow: true, secretRow: true}
	tokens := &memTokens{}
	locks := &memLock{}
	user := &models.User{ID: uuid.New()}
	svc := testCloudService(identity, install, tokens, &recordingAdmin{})
	svc.locks = locks

	err := svc.ConfirmCloudEmailCode(context.Background(), user, "owner@example.com", " 123456 ")
	require.NoError(t, err)
	require.Equal(t, []int64{userRefreshLockKey(user.ID)}, locks.keys)
	require.Equal(t, 1, tokens.saves)
	require.Equal(t, "access-secret", tokens.session.Access)
	require.Equal(t, "refresh-secret", tokens.session.Refresh)
	require.Equal(t, "123456", identity.lastCode)
	require.Equal(t, 0, identity.createCalls)
}

func TestConfirmDoesNotSpendCodeWithoutLock(t *testing.T) {
	identity := &fakeIdentity{exchange: oauth.TokenPair{AccessToken: "access-secret", RefreshToken: "refresh-secret"}}
	install := &memInstall{uuid: "stored-client", secret: "stored-secret", uuidRow: true, secretRow: true}
	tokens := &memTokens{}
	svc := testCloudService(identity, install, tokens, &recordingAdmin{})
	svc.locks = busyLock{}

	err := svc.ConfirmCloudEmailCode(context.Background(), &models.User{ID: uuid.New()}, "owner@example.com", "123456")
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Empty(t, identity.lastCode)
	require.Equal(t, 0, tokens.saves)
}

func TestConfirmRejectsInvalidCode(t *testing.T) {
	identity := &fakeIdentity{exchangeStatus: http.StatusUnprocessableEntity}
	install := &memInstall{uuid: "stored-client", secret: "stored-secret", uuidRow: true, secretRow: true}
	svc := testCloudService(identity, install, &memTokens{}, &recordingAdmin{})

	err := svc.ConfirmCloudEmailCode(context.Background(), &models.User{ID: uuid.New()}, "owner@example.com", "000000")
	require.ErrorIs(t, err, ErrInvalidCloudCode)
	require.NotContains(t, err.Error(), "identity service")
}

func TestExpiredAccessRefreshesOnce(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	fresh := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{refresh: oauth.TokenPair{AccessToken: fresh, RefreshToken: "rotated-refresh"}}
	tokens := &memTokens{session: oauthSession{
		Access:    unsignedJWT(now.Add(-time.Minute).Unix()),
		Refresh:   "old-refresh",
		ExpiresAt: now.Add(-time.Minute),
	}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }
	userID := uuid.New()

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	tokensOut := make(chan string, 2)
	start := make(chan struct{})
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			token, err := svc.cloudAccess(context.Background(), userID)
			errs <- err
			tokensOut <- token
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(tokensOut)
	for err := range errs {
		require.NoError(t, err)
	}
	for token := range tokensOut {
		require.Equal(t, fresh, token)
	}

	require.Equal(t, 1, identity.refreshCalls)
	require.Equal(t, "rotated-refresh", tokens.session.Refresh)
	require.Equal(t, fresh, tokens.session.Access)
}

func TestRefreshUnauthorizedClearsSession(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	identity := &fakeIdentity{refreshStatus: http.StatusUnauthorized}
	tokens := &memTokens{session: oauthSession{Access: "stale", Refresh: "old-refresh", ExpiresAt: now.Add(-time.Hour)}}
	admin := &recordingAdmin{}
	svc := testCloudService(identity, &memInstall{}, tokens, admin)
	svc.clock = func() time.Time { return now }
	user := &models.User{
		ID:         uuid.New(),
		DvnetToken: pgtype.Text{String: "legacy-token", Valid: true},
	}

	data, err := svc.GetOwnerData(context.Background(), user)
	require.NoError(t, err)
	require.False(t, data.IsAuthorized)
	require.Equal(t, 1, tokens.clears)
	require.Empty(t, tokens.session.Refresh)
	require.Empty(t, admin.tokens)
}

func TestLegacyTokenDoesNotAuthorizeOwnerData(t *testing.T) {
	identity := &fakeIdentity{}
	admin := &recordingAdmin{}
	svc := testCloudService(identity, &memInstall{}, &memTokens{}, admin)
	user := &models.User{DvnetToken: pgtype.Text{String: "legacy-token", Valid: true}}

	data, err := svc.GetOwnerData(context.Background(), user)
	require.NoError(t, err)
	require.False(t, data.IsAuthorized)
	require.Equal(t, 0, identity.userCalls)
	require.Equal(t, 0, admin.ownerCalls)
}

func TestIdentityUnauthorizedDoesNotClearCloudSession(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{userStatus: http.StatusUnauthorized}
	admin := &recordingAdmin{}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, admin)
	svc.clock = func() time.Time { return now }

	data, err := svc.GetOwnerData(context.Background(), &models.User{ID: uuid.New()})
	require.NoError(t, err)
	require.False(t, data.IsAuthorized)
	require.Empty(t, data.OwnerID)
	require.Empty(t, data.IdentityUUID)
	require.Equal(t, 0, tokens.clears)
	require.Equal(t, "refresh", tokens.session.Refresh)
	require.Equal(t, []string{access}, identity.userTokens)
	require.Equal(t, 0, identity.addressCalls)
	require.Equal(t, 0, admin.ownerCalls)
}

func TestOwnerDataUsesIdentityAccount(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	accountID := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	telegram := "desk"
	identity := &fakeIdentity{user: oauth.User{
		UUID:     accountID,
		Balance:  decimal.RequireFromString("12.50"),
		Telegram: &telegram,
	}}
	admin := &recordingAdmin{}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, admin)
	svc.clock = func() time.Time { return now }
	processingOwnerID := uuid.New()

	data, err := svc.GetOwnerData(context.Background(), &models.User{
		ID:                uuid.New(),
		ProcessingOwnerID: uuid.NullUUID{UUID: processingOwnerID, Valid: true},
		DvnetToken:        pgtype.Text{String: "legacy-token", Valid: true},
	})
	require.NoError(t, err)
	require.True(t, data.IsAuthorized)
	require.Equal(t, processingOwnerID.String(), data.OwnerID)
	require.Equal(t, accountID.String(), data.IdentityUUID)
	require.True(t, data.Balance.Equal(decimal.RequireFromString("12.50")))
	require.NotNil(t, data.Telegram)
	require.Equal(t, "desk", *data.Telegram)
	require.Equal(t, []string{access}, identity.userTokens)
	require.Equal(t, 0, identity.addressCalls)
	require.NotContains(t, identity.userTokens, "legacy-token")
	require.Equal(t, 0, admin.ownerCalls)
}

func TestOwnerDataIdentityFailureStaysUnavailable(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{userStatus: http.StatusBadGateway}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	_, err := svc.GetOwnerData(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Equal(t, 0, tokens.clears)
	require.Equal(t, 0, identity.addressCalls)
}

func TestTopUpAddressesUsesIdentity(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{addresses: []oauth.TopUpAddress{{
		CurrencyID: "USDT.Tron",
		Blockchain: "tron",
		Address:    "TAddress",
	}}}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	addresses, err := svc.GetTopUpAddresses(context.Background(), &models.User{ID: uuid.New()})
	require.NoError(t, err)
	require.Equal(t, []TopUpAddress{{
		CurrencyID: "USDT.Tron",
		Blockchain: "tron",
		Address:    "TAddress",
	}}, addresses)
	require.Equal(t, []string{access}, identity.addressTokens)
	require.Equal(t, 0, identity.userCalls)
}

func TestTopUpAddressesWhenNotLinked(t *testing.T) {
	identity := &fakeIdentity{}
	svc := testCloudService(identity, &memInstall{}, &memTokens{}, &recordingAdmin{})

	_, err := svc.GetTopUpAddresses(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudNotLinked)
	require.Equal(t, 0, identity.addressCalls)
}

func TestTopUpAddressesFailureStaysUnavailable(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{
		user:          oauth.User{UUID: uuid.MustParse("22222222-2222-2222-2222-222222222222")},
		addressStatus: http.StatusBadGateway,
	}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	_, err := svc.GetTopUpAddresses(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Equal(t, 0, tokens.clears)
	require.Equal(t, []string{access}, identity.addressTokens)
}

func TestTopUpAddressesUnauthorizedIsNotLinked(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{addressStatus: http.StatusUnauthorized}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	_, err := svc.GetTopUpAddresses(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudNotLinked)
	require.Equal(t, 0, tokens.clears)
	require.Equal(t, []string{access}, identity.addressTokens)
}

func TestTopUpAddressesRejectsIncompleteAddress(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{
		user: oauth.User{UUID: uuid.MustParse("22222222-2222-2222-2222-222222222222")},
		addresses: []oauth.TopUpAddress{{
			CurrencyID: "USDT.Tron",
			Blockchain: "tron",
		}},
	}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	_, err := svc.GetTopUpAddresses(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Equal(t, 0, tokens.clears)
}

func TestUnlinkRevokesOnlyThisSession(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	const sessionID = "33333333-3333-3333-3333-333333333333"
	access := unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), sessionID)
	identity := &fakeIdentity{}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	install := &memInstall{uuid: "stored-client", secret: "stored-secret", uuidRow: true, secretRow: true}
	locks := &memLock{}
	user := &models.User{ID: uuid.New()}
	svc := testCloudService(identity, install, tokens, &recordingAdmin{})
	svc.locks = locks
	svc.clock = func() time.Time { return now }

	err := svc.UnlinkCloudAccount(context.Background(), user)
	require.NoError(t, err)
	require.Equal(t, []int64{userRefreshLockKey(user.ID)}, locks.keys)
	require.Equal(t, 0, identity.refreshCalls)
	require.Equal(t, 1, identity.revokeCalls)
	require.Equal(t, sessionID, identity.revokedSession)
	require.Equal(t, access, identity.revokedToken)
	require.Equal(t, 1, tokens.clears)
	require.Empty(t, tokens.session.Refresh)
	require.Equal(t, 0, install.saves)
	require.Equal(t, "stored-secret", install.secret)

	data, err := svc.GetOwnerData(context.Background(), user)
	require.NoError(t, err)
	require.False(t, data.IsAuthorized)
}

func TestUnlinkRefreshesBeforeRevoke(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	const sessionID = "44444444-4444-4444-4444-444444444444"
	fresh := unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), sessionID)
	identity := &fakeIdentity{refresh: oauth.TokenPair{AccessToken: fresh, RefreshToken: "rotated-refresh"}}
	tokens := &memTokens{session: oauthSession{
		Access:    unsignedJWT(now.Add(-time.Minute).Unix()),
		Refresh:   "old-refresh",
		ExpiresAt: now.Add(-time.Minute),
	}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
	require.NoError(t, err)
	require.Equal(t, 1, identity.refreshCalls)
	require.Equal(t, "old-refresh", identity.lastRefresh)
	require.Equal(t, 1, identity.revokeCalls)
	require.Equal(t, sessionID, identity.revokedSession)
	require.Equal(t, fresh, identity.revokedToken)
	require.Equal(t, 1, tokens.clears)
	require.Empty(t, tokens.session.Refresh)
}

func TestUnlinkKeepsRotatedTokenWhenRevokeFails(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	const sessionID = "55555555-5555-5555-5555-555555555555"
	fresh := unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), sessionID)
	identity := &fakeIdentity{
		refresh:      oauth.TokenPair{AccessToken: fresh, RefreshToken: "rotated-refresh"},
		revokeStatus: http.StatusBadGateway,
	}
	tokens := &memTokens{session: oauthSession{Access: "stale", Refresh: "old-refresh", ExpiresAt: now.Add(-time.Hour)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Equal(t, 1, identity.revokeCalls)
	require.Equal(t, fresh, identity.revokedToken)
	require.Equal(t, 0, tokens.clears)
	require.Equal(t, "rotated-refresh", tokens.session.Refresh)
	require.Equal(t, fresh, tokens.session.Access)
}

func TestUnlinkClearsWhenIdentitySessionIsAlreadyGone(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name          string
		refreshStatus int
		revokeStatus  int
		access        string
	}{
		{name: "refresh rejected", refreshStatus: http.StatusUnauthorized, access: unsignedJWT(now.Add(-time.Minute).Unix())},
		{
			name:          "revoke rejected",
			refreshStatus: http.StatusUnauthorized,
			revokeStatus:  http.StatusUnauthorized,
			access:        unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), "33333333-3333-3333-3333-333333333333"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identity := &fakeIdentity{refreshStatus: tt.refreshStatus, revokeStatus: tt.revokeStatus}
			tokens := &memTokens{session: oauthSession{Access: tt.access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
			svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
			svc.clock = func() time.Time { return now }

			err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
			require.NoError(t, err)
			require.Equal(t, 1, tokens.clears)
			require.Empty(t, tokens.session.Refresh)
			if tt.revokeStatus == 0 {
				require.Equal(t, 0, identity.revokeCalls)
			}
			if tt.revokeStatus != 0 {
				require.Equal(t, 1, identity.refreshCalls)
			}
		})
	}
}

func TestUnlinkRefreshesWhenLiveRevokeIsRejected(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	const oldSession = "33333333-3333-3333-3333-333333333333"
	const newSession = "44444444-4444-4444-4444-444444444444"
	access := unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), oldSession)
	fresh := unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), newSession)
	identity := &fakeIdentity{
		refresh:         oauth.TokenPair{AccessToken: fresh, RefreshToken: "rotated-refresh"},
		revokeStatus:    http.StatusUnauthorized,
		revokeFailLimit: 1,
	}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "old-refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
	require.NoError(t, err)
	require.Equal(t, 1, identity.refreshCalls)
	require.Equal(t, 2, identity.revokeCalls)
	require.Equal(t, newSession, identity.revokedSession)
	require.Equal(t, fresh, identity.revokedToken)
	require.Equal(t, 1, tokens.clears)
	require.Empty(t, tokens.session.Refresh)
}

func TestUnlinkKeepsLiveTokenWhenRefreshFailsAfterRejectedRevoke(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWTWithSession(now.Add(10*time.Minute).Unix(), "33333333-3333-3333-3333-333333333333")
	identity := &fakeIdentity{revokeStatus: http.StatusUnauthorized, refreshStatus: http.StatusBadGateway}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "old-refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudUnavailable)
	require.Equal(t, 1, identity.revokeCalls)
	require.Equal(t, 1, identity.refreshCalls)
	require.Equal(t, 0, tokens.clears)
	require.Equal(t, access, tokens.session.Access)
	require.Equal(t, "old-refresh", tokens.session.Refresh)
}

func TestUnlinkKeepsTokensWhenSessionCannotBeRevoked(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	live := unsignedJWT(now.Add(10 * time.Minute).Unix())
	expired := unsignedJWT(now.Add(-time.Minute).Unix())
	rotated := unsignedJWT(now.Add(10 * time.Minute).Unix())

	tests := []struct {
		name          string
		access        string
		refresh       string
		refreshStatus int
		refreshed     oauth.TokenPair
		wantAccess    string
		wantRefresh   string
		refreshCalls  int
	}{
		{
			name:        "live token without session id",
			access:      live,
			wantAccess:  live,
			wantRefresh: "",
		},
		{
			name:          "live token whose refresh is rejected",
			access:        live,
			refresh:       "old-refresh",
			refreshStatus: http.StatusUnauthorized,
			wantAccess:    live,
			wantRefresh:   "old-refresh",
			refreshCalls:  1,
		},
		{
			name:          "refresh unavailable",
			access:        expired,
			refresh:       "old-refresh",
			refreshStatus: http.StatusBadGateway,
			wantAccess:    expired,
			wantRefresh:   "old-refresh",
			refreshCalls:  1,
		},
		{
			name:         "rotated token without session id",
			access:       expired,
			refresh:      "old-refresh",
			refreshed:    oauth.TokenPair{AccessToken: rotated, RefreshToken: "rotated-refresh"},
			wantAccess:   rotated,
			wantRefresh:  "rotated-refresh",
			refreshCalls: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expires := now.Add(10 * time.Minute)
			if tt.access == expired {
				expires = now.Add(-time.Hour)
			}
			identity := &fakeIdentity{refresh: tt.refreshed, refreshStatus: tt.refreshStatus}
			tokens := &memTokens{session: oauthSession{Access: tt.access, Refresh: tt.refresh, ExpiresAt: expires}}
			svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
			svc.clock = func() time.Time { return now }

			err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
			require.ErrorIs(t, err, ErrCloudUnavailable)
			require.Equal(t, tt.refreshCalls, identity.refreshCalls)
			require.Equal(t, 0, identity.revokeCalls)
			require.Equal(t, 0, tokens.clears)
			require.Equal(t, tt.wantAccess, tokens.session.Access)
			require.Equal(t, tt.wantRefresh, tokens.session.Refresh)
		})
	}
}

func TestUnlinkAlreadyEmptyIsSuccess(t *testing.T) {
	identity := &fakeIdentity{}
	tokens := &memTokens{}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})

	err := svc.UnlinkCloudAccount(context.Background(), &models.User{ID: uuid.New()})
	require.NoError(t, err)
	require.Equal(t, 0, identity.refreshCalls)
	require.Equal(t, 0, identity.revokeCalls)
	require.Equal(t, 0, tokens.clears)
}

func TestTelegramLinkUsesCloudAccess(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	admin := &recordingAdmin{}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh"}}
	svc := testCloudService(&fakeIdentity{}, &memInstall{}, tokens, admin)
	svc.clock = func() time.Time { return now }
	svc.settingsService = mapSettings{values: map[string]string{
		setting.ProcessingClientID: "processing-client",
		setting.DvAdminSecretKey:   "processing-secret",
	}}

	link, err := svc.GenerateTgLink(context.Background(), &models.User{
		ID:         uuid.New(),
		DvnetToken: pgtype.Text{String: "legacy-token", Valid: true},
	})
	require.NoError(t, err)
	require.Equal(t, "https://t.me/example", link)
	require.Equal(t, []string{access}, admin.tokens)
}

func TestCloudAccessTokenUsesStoredSession(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	access := unsignedJWT(now.Add(10 * time.Minute).Unix())
	identity := &fakeIdentity{}
	tokens := &memTokens{session: oauthSession{Access: access, Refresh: "refresh", ExpiresAt: now.Add(10 * time.Minute)}}
	svc := testCloudService(identity, &memInstall{}, tokens, &recordingAdmin{})
	svc.clock = func() time.Time { return now }

	token, err := svc.CloudAccessToken(context.Background(), &models.User{ID: uuid.New()})
	require.NoError(t, err)
	require.Equal(t, access, token)
	require.Equal(t, 0, identity.refreshCalls)
}

func TestCloudAccessTokenRequiresLinkedSession(t *testing.T) {
	svc := testCloudService(&fakeIdentity{}, &memInstall{}, &memTokens{}, &recordingAdmin{})

	_, err := svc.CloudAccessToken(context.Background(), nil)
	require.ErrorIs(t, err, ErrCloudNotLinked)

	_, err = svc.CloudAccessToken(context.Background(), &models.User{ID: uuid.New()})
	require.ErrorIs(t, err, ErrCloudNotLinked)
}

func testCloudService(identity *fakeIdentity, install *memInstall, tokens *memTokens, admin *recordingAdmin) *Service {
	return &Service{
		CloudAccount: &CloudAccount{
			logger:   logger.New("test", mxlogger.Config{Level: "fatal"}),
			identity: identity,
			locks:    &memLock{},
			install:  install,
			tokens:   tokens,
		},
		dvAuth: admin,
	}
}

func unsignedJWT(exp int64) string {
	return unsignedJWTWithSession(exp, "")
}

func unsignedJWTWithSession(exp int64, sessionID string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	claims := fmt.Sprintf(`{"exp":%d}`, exp)
	if sessionID != "" {
		claims = fmt.Sprintf(`{"exp":%d,"sid":"%s"}`, exp, sessionID)
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(claims))
	return header + "." + payload + ".sig"
}

// busyLock fails like an advisory lock whose wait timed out.
type busyLock struct{}

func (busyLock) WithLock(context.Context, int64, func(context.Context, lockedDB) error) error {
	return context.DeadlineExceeded
}

type memLock struct {
	mu   sync.Mutex
	keys []int64
}

func (m *memLock) WithLock(ctx context.Context, key int64, fn func(context.Context, lockedDB) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys = append(m.keys, key)
	return fn(ctx, nil)
}

type memInstall struct {
	mu                 sync.Mutex
	uuid, secret       string
	uuidRow, secretRow bool
	saves              int
}

func (m *memInstall) Load(context.Context, lockedDB) (string, string, installState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.uuid, m.secret, classifyInstall(m.uuid, m.secret, m.uuidRow, m.secretRow), nil
}

func (m *memInstall) Save(_ context.Context, _ lockedDB, clientUUID, clientSecret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uuid = clientUUID
	m.secret = clientSecret
	m.uuidRow = true
	m.secretRow = true
	m.saves++
	return nil
}

type memTokens struct {
	mu      sync.Mutex
	session oauthSession
	byUser  map[uuid.UUID]oauthSession
	getErr  error
	saves   int
	clears  int
}

func (m *memTokens) Get(_ context.Context, _ lockedDB, id uuid.UUID) (oauthSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return oauthSession{}, m.getErr
	}
	if m.byUser != nil {
		return m.byUser[id], nil
	}
	return m.session, nil
}

func (m *memTokens) Save(_ context.Context, _ lockedDB, _ uuid.UUID, session oauthSession) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.session = session
	m.saves++
	return nil
}

func (m *memTokens) Clear(context.Context, lockedDB, uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.session = oauthSession{}
	m.clears++
	return nil
}

type fakeIdentity struct {
	mu              sync.Mutex
	createCalls     int
	requestCalls    int
	refreshCalls    int
	userCalls       int
	revokeCalls     int
	requestStatus   int
	exchangeStatus  int
	refreshStatus   int
	userStatus      int
	revokeStatus    int
	revokeFailLimit int
	exchange        oauth.TokenPair
	refresh         oauth.TokenPair
	user            oauth.User
	userTokens      []string
	lastEmail       string
	lastClient      string
	lastSecret      string
	lastCode        string
	lastRefresh     string
	revokedSession  string
	revokedToken    string
	addressCalls    int
	addressStatus   int
	addresses       []oauth.TopUpAddress
	addressTokens   []string
}

func (f *fakeIdentity) CreateInstallation(context.Context) (oauth.InstallationClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	return oauth.InstallationClient{UUID: "issued-client", Secret: "issued-secret"}, nil
}

func (f *fakeIdentity) RequestEmailCode(_ context.Context, email, clientUUID, clientSecret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requestCalls++
	f.lastEmail = email
	f.lastClient = clientUUID
	f.lastSecret = clientSecret
	if f.requestStatus != 0 {
		return &oauth.StatusError{Status: f.requestStatus}
	}
	return nil
}

func (f *fakeIdentity) ExchangeEmailCode(_ context.Context, _, code, _, _ string) (oauth.TokenPair, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastCode = code
	if f.exchangeStatus != 0 {
		return oauth.TokenPair{}, &oauth.StatusError{Status: f.exchangeStatus}
	}
	return f.exchange, nil
}

func (f *fakeIdentity) Refresh(_ context.Context, refreshToken string) (oauth.TokenPair, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshCalls++
	f.lastRefresh = refreshToken
	if f.refreshStatus != 0 {
		return oauth.TokenPair{}, &oauth.StatusError{Status: f.refreshStatus}
	}
	return f.refresh, nil
}

func (f *fakeIdentity) RevokeSession(_ context.Context, accessToken, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokeCalls++
	f.revokedToken = accessToken
	f.revokedSession = sessionID
	if f.revokeStatus != 0 && (f.revokeFailLimit == 0 || f.revokeCalls <= f.revokeFailLimit) {
		return &oauth.StatusError{Status: f.revokeStatus}
	}
	return nil
}

func (f *fakeIdentity) CurrentUser(_ context.Context, accessToken string) (oauth.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userCalls++
	f.userTokens = append(f.userTokens, accessToken)
	if f.userStatus != 0 {
		return oauth.User{}, &oauth.StatusError{Status: f.userStatus}
	}
	return f.user, nil
}

func (f *fakeIdentity) TopUpAddresses(_ context.Context, accessToken string) ([]oauth.TopUpAddress, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addressCalls++
	f.addressTokens = append(f.addressTokens, accessToken)
	if f.addressStatus != 0 {
		return nil, &oauth.StatusError{Status: f.addressStatus}
	}
	if f.addresses == nil {
		return []oauth.TopUpAddress{}, nil
	}
	return f.addresses, nil
}

type recordingAdmin struct {
	mu         sync.Mutex
	tokens     []string
	ownerCalls int
}

func (a *recordingAdmin) record(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens = append(a.tokens, token)
	a.ownerCalls++
}

func (a *recordingAdmin) GetAuthCode(context.Context, adminrequests.InitAuthRequest) (*adminresponses.InitAuthResponse, error) {
	return &adminresponses.InitAuthResponse{}, nil
}

func (a *recordingAdmin) InitOwnerTg(_ context.Context, token string) (*adminresponses.InitOwnerTgResponse, error) {
	a.record(token)
	return &adminresponses.InitOwnerTgResponse{Link: "https://t.me/example"}, nil
}

func (a *recordingAdmin) ConfirmUnlinkTg(context.Context, string, string) error { return nil }

func (a *recordingAdmin) UnlinkOwnerTg(context.Context, uuid.UUID, string) error { return nil }

type mapSettings struct {
	values map[string]string
}

func (m mapSettings) GetRootSetting(_ context.Context, name string) (*models.Setting, error) {
	value, ok := m.values[name]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return &models.Setting{Name: name, Value: value}, nil
}

func (mapSettings) SetRootSetting(context.Context, string, string) (*models.Setting, error) {
	return &models.Setting{}, nil
}
func (mapSettings) GetRootSettings(context.Context) ([]*models.Setting, error) { return nil, nil }
func (mapSettings) GetRootSettingsByNames(context.Context, []string) ([]*models.Setting, error) {
	return nil, nil
}
func (mapSettings) GetRootSettingsList(context.Context) ([]setting.Dto, error) { return nil, nil }
func (mapSettings) RemoveRootSetting(context.Context, string) error            { return nil }
func (mapSettings) GetMailerSettings(context.Context) (*settings.MailerSettings, error) {
	return &settings.MailerSettings{}, nil
}

func (mapSettings) GetModelSetting(context.Context, string, setting.IModelSetting) (*models.Setting, error) {
	return &models.Setting{}, nil
}

func (mapSettings) SetModelSetting(context.Context, setting.UpdateDTO, ...repos.Option) error {
	return nil
}

func (mapSettings) GetAvailableModelSettings(context.Context, setting.IModelSetting) ([]setting.Dto, error) {
	return nil, nil
}
func (mapSettings) RemoveSetting(context.Context, *models.User, string) error { return nil }
func (mapSettings) GetStoreModelSetting(context.Context, string, setting.IModelSetting) (*models.Setting, error) {
	return &models.Setting{}, nil
}

func (mapSettings) SetStoreModelSetting(context.Context, setting.UpdateDTO, ...repos.Option) error {
	return nil
}

func (mapSettings) GetAvailableStoreModelSettings(context.Context, setting.IModelSetting) ([]setting.Dto, error) {
	return nil, nil
}

func (mapSettings) RemoveStoreModelSetting(context.Context, *models.Store, string) error { return nil }

func (mapSettings) Is2faRequired(string) bool { return false }

var _ setting.ISettingService = mapSettings{}
