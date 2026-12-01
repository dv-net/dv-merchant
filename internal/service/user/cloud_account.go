package user

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_settings"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_users"
	"github.com/dv-net/dv-merchant/pkg/oauth"
	"github.com/dv-net/dv-merchant/pkg/pgtypeutils"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// installationClientLockKey serializes the one-time identity client registration.
	installationClientLockKey int64 = 0x4F41555448434C31
	accessRefreshSkew               = 30 * time.Second
	fallbackAccessTTL               = 6 * time.Minute
)

type identityAPI interface {
	CreateInstallation(ctx context.Context) (oauth.InstallationClient, error)
	RequestEmailCode(ctx context.Context, email, clientUUID, clientSecret string) error
	ExchangeEmailCode(ctx context.Context, email, code, clientUUID, clientSecret string) (oauth.TokenPair, error)
	Refresh(ctx context.Context, refreshToken string) (oauth.TokenPair, error)
}

type advisoryLocker interface {
	WithLock(ctx context.Context, key int64, fn func(context.Context) error) error
}

type installState int

const (
	installMissing installState = iota
	installReady
	installIncomplete
)

type installationStore interface {
	Load(ctx context.Context) (clientUUID, clientSecret string, state installState, err error)
	Save(ctx context.Context, clientUUID, clientSecret string) error
}

type oauthSession struct {
	Access    string
	Refresh   string
	ExpiresAt time.Time
}

type oauthTokenStore interface {
	Get(ctx context.Context, userID uuid.UUID) (oauthSession, error)
	Save(ctx context.Context, userID uuid.UUID, session oauthSession) error
	Clear(ctx context.Context, userID uuid.UUID) error
}

var _ identityAPI = (*oauth.Client)(nil)

func (s *Service) initCloud() {
	var baseURL string
	var timeout time.Duration
	if s.cfg != nil {
		baseURL = s.cfg.Oauth.BaseURL
		timeout = s.cfg.HTTP.ReadTimeout
	}
	s.identity = oauth.New(baseURL, timeout)
	if s.storage != nil {
		s.locks = pgAdvisoryLocker{pool: s.storage.PSQLConn()}
	}
	s.install = serviceInstallation{svc: s}
	s.tokens = serviceTokens{svc: s}
}

func (s *Service) RequestCloudEmailCode(ctx context.Context, _ *models.User, email string) error {
	email, err := normalizeCloudEmail(email)
	if err != nil {
		return err
	}
	clientUUID, secret, err := s.ensureInstallation(ctx)
	if err != nil {
		return err
	}
	if err = s.identity.RequestEmailCode(ctx, email, clientUUID, secret); err != nil {
		s.logCloud("request cloud email code", err)
		return ErrCloudUnavailable
	}
	return nil
}

func (s *Service) ConfirmCloudEmailCode(ctx context.Context, user *models.User, email, code string) error {
	if user == nil {
		return ErrCloudUnavailable
	}
	email, err := normalizeCloudEmail(email)
	if err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return ErrInvalidCloudCode
	}

	clientUUID, secret, err := s.ensureInstallation(ctx)
	if err != nil {
		return err
	}
	pair, err := s.identity.ExchangeEmailCode(ctx, email, code, clientUUID, secret)
	if err != nil {
		var status *oauth.StatusError
		if errors.As(err, &status) && status.Status == http.StatusUnprocessableEntity {
			return ErrInvalidCloudCode
		}
		s.logCloud("confirm cloud email code", err)
		return ErrCloudUnavailable
	}

	expires := s.currentTime().Add(fallbackAccessTTL)
	if exp, ok := jwtExpiry(pair.AccessToken); ok {
		expires = exp
	}
	if err = s.tokens.Save(ctx, user.ID, oauthSession{
		Access:    pair.AccessToken,
		Refresh:   pair.RefreshToken,
		ExpiresAt: expires,
	}); err != nil {
		s.logCloud("store cloud session", err)
		return ErrCloudUnavailable
	}
	return nil
}

func (s *Service) cloudBearer(ctx context.Context, user *models.User) (context.Context, string, error) {
	if user == nil {
		return ctx, "", ErrCloudNotLinked
	}
	token, err := s.cloudAccess(ctx, user.ID)
	if err != nil {
		return ctx, "", err
	}
	ctx, err = s.prepareDvNetContext(ctx)
	if err != nil {
		return ctx, "", err
	}
	return ctx, token, nil
}

func (s *Service) cloudAccess(ctx context.Context, userID uuid.UUID) (string, error) {
	session, err := s.tokens.Get(ctx, userID)
	if err != nil {
		s.logCloud("load cloud session", err)
		return "", ErrCloudUnavailable
	}
	if session.Refresh == "" {
		return "", ErrCloudNotLinked
	}
	if accessStillValid(session.Access, session.ExpiresAt, s.currentTime()) {
		return session.Access, nil
	}

	var token string
	err = s.locked(ctx, userRefreshLockKey(userID), func(ctx context.Context) error {
		session, err := s.tokens.Get(ctx, userID)
		if err != nil {
			s.logCloud("load cloud session", err)
			return ErrCloudUnavailable
		}
		if session.Refresh == "" {
			return ErrCloudNotLinked
		}
		if accessStillValid(session.Access, session.ExpiresAt, s.currentTime()) {
			token = session.Access
			return nil
		}

		pair, err := s.identity.Refresh(ctx, session.Refresh)
		if err != nil {
			var status *oauth.StatusError
			if errors.As(err, &status) && status.Status == http.StatusUnauthorized {
				if clearErr := s.tokens.Clear(ctx, userID); clearErr != nil {
					s.logCloud("clear cloud session", clearErr)
				}
				return ErrCloudNotLinked
			}
			s.logCloud("refresh cloud session", err)
			return ErrCloudUnavailable
		}

		expires := s.currentTime().Add(fallbackAccessTTL)
		if exp, ok := jwtExpiry(pair.AccessToken); ok {
			expires = exp
		}
		if err = s.tokens.Save(ctx, userID, oauthSession{
			Access:    pair.AccessToken,
			Refresh:   pair.RefreshToken,
			ExpiresAt: expires,
		}); err != nil {
			s.logCloud("store cloud session", err)
			return ErrCloudUnavailable
		}
		token = pair.AccessToken
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Service) ensureInstallation(ctx context.Context) (string, string, error) {
	clientUUID, secret, state, err := s.install.Load(ctx)
	if err != nil {
		s.logCloud("load installation client", err)
		return "", "", ErrCloudUnavailable
	}
	if state == installReady {
		return clientUUID, secret, nil
	}
	if state == installIncomplete {
		return "", "", ErrCloudUnavailable
	}

	var outUUID, outSecret string
	err = s.locked(ctx, installationClientLockKey, func(ctx context.Context) error {
		clientUUID, secret, state, err := s.install.Load(ctx)
		if err != nil {
			s.logCloud("load installation client", err)
			return ErrCloudUnavailable
		}
		switch state {
		case installReady:
			outUUID, outSecret = clientUUID, secret
			return nil
		case installIncomplete:
			return ErrCloudUnavailable
		}

		created, err := s.identity.CreateInstallation(ctx)
		if err != nil {
			s.logCloud("create installation client", err)
			return ErrCloudUnavailable
		}
		if err = s.install.Save(ctx, created.UUID, created.Secret); err != nil {
			s.logCloud("installation client issued but not stored", redactSecret(err, created.Secret))
			return ErrCloudUnavailable
		}
		outUUID, outSecret = created.UUID, created.Secret
		return nil
	})
	if err != nil {
		return "", "", err
	}
	return outUUID, outSecret, nil
}

func (s *Service) locked(ctx context.Context, key int64, fn func(context.Context) error) error {
	if s.locks == nil {
		s.logCloud("cloud account lock", errors.New("lock is not configured"))
		return ErrCloudUnavailable
	}
	err := s.locks.WithLock(ctx, key, fn)
	if err == nil || isCloudSentinel(err) {
		return err
	}
	s.logCloud("cloud account lock", err)
	return ErrCloudUnavailable
}

func (s *Service) logCloud(message string, err error) {
	if s.logger == nil || err == nil {
		return
	}
	s.logger.Errorw(message, "error", err)
}

func (s *Service) currentTime() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func isCloudSentinel(err error) bool {
	return errors.Is(err, ErrCloudNotLinked) ||
		errors.Is(err, ErrCloudUnavailable) ||
		errors.Is(err, ErrInvalidCloudEmail) ||
		errors.Is(err, ErrInvalidCloudCode)
}

func normalizeCloudEmail(email string) (string, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || addr.Address == "" {
		return "", ErrInvalidCloudEmail
	}
	return addr.Address, nil
}

func accessStillValid(access string, stored time.Time, now time.Time) bool {
	if access == "" {
		return false
	}
	deadline := now.Add(accessRefreshSkew)
	if exp, ok := jwtExpiry(access); ok {
		return exp.After(deadline)
	}
	return !stored.IsZero() && stored.After(deadline)
}

func jwtExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err = json.Unmarshal(payload, &claims); err != nil || claims.Exp == 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Exp, 0), true
}

func userRefreshLockKey(id uuid.UUID) int64 {
	sum := sha256.Sum256(id[:])
	key := int64(binary.BigEndian.Uint64(sum[:8]))
	if key == installationClientLockKey {
		key++
	}
	return key
}

func classifyInstall(clientUUID, clientSecret string, uuidRow, secretRow bool) installState {
	if uuidRow && secretRow && clientUUID != "" && clientSecret != "" {
		return installReady
	}
	if uuidRow || secretRow {
		return installIncomplete
	}
	return installMissing
}

type pgAdvisoryLocker struct {
	pool *pgxpool.Pool
}

func (l pgAdvisoryLocker) WithLock(ctx context.Context, key int64, fn func(context.Context) error) error {
	if l.pool == nil {
		return errors.New("database pool is not configured")
	}
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		return err
	}
	// The caller context may already be cancelled; the session lock still has to be released.
	unlockCtx := context.WithoutCancel(ctx)
	defer func() {
		if _, unlockErr := conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", key); unlockErr != nil {
			// A failed unlock must not return the session to the pool still holding the lock.
			_ = conn.Conn().Close(unlockCtx)
		}
	}()
	return fn(ctx)
}

type serviceInstallation struct {
	svc *Service
}

func (a serviceInstallation) Load(ctx context.Context) (string, string, installState, error) {
	clientUUID, uuidRow, err := a.one(ctx, setting.OAuthClientUUID)
	if err != nil {
		return "", "", installMissing, err
	}
	clientSecret, secretRow, err := a.one(ctx, setting.OAuthClientSecret)
	if err != nil {
		return "", "", installMissing, err
	}
	return clientUUID, clientSecret, classifyInstall(clientUUID, clientSecret, uuidRow, secretRow), nil
}

func (a serviceInstallation) one(ctx context.Context, name string) (string, bool, error) {
	row, err := a.svc.settingsService.GetRootSetting(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	if row == nil {
		return "", false, nil
	}
	return row.Value, true, nil
}

func (a serviceInstallation) Save(ctx context.Context, clientUUID, clientSecret string) error {
	err := repos.BeginTxFunc(ctx, a.svc.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		store := a.svc.storage.Settings(repos.WithTx(tx))
		if _, err := store.Create(ctx, repo_settings.CreateParams{
			Name:      setting.OAuthClientUUID,
			Value:     clientUUID,
			IsMutable: false,
		}); err != nil {
			return err
		}
		_, err := store.Create(ctx, repo_settings.CreateParams{
			Name:      setting.OAuthClientSecret,
			Value:     clientSecret,
			IsMutable: false,
		})
		return err
	})
	if err != nil {
		return err
	}

	if _, err = a.svc.settingsService.SetRootSetting(ctx, setting.OAuthClientUUID, clientUUID); err != nil {
		a.svc.logCloud("cloud client stored but not cached", redactSecret(err, clientSecret))
	}
	if _, err = a.svc.settingsService.SetRootSetting(ctx, setting.OAuthClientSecret, clientSecret); err != nil {
		a.svc.logCloud("cloud client stored but not cached", redactSecret(err, clientSecret))
	}
	return nil
}

func redactSecret(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "[redacted]"))
}

type serviceTokens struct {
	svc *Service
}

func (a serviceTokens) Get(ctx context.Context, userID uuid.UUID) (oauthSession, error) {
	row, err := a.svc.storage.Users().GetOAuthTokens(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return oauthSession{}, nil
		}
		return oauthSession{}, err
	}
	session := oauthSession{}
	if row.OauthAccessToken.Valid {
		session.Access = row.OauthAccessToken.String
	}
	if row.OauthRefreshToken.Valid {
		session.Refresh = row.OauthRefreshToken.String
	}
	if row.OauthAccessExpiresAt.Valid {
		session.ExpiresAt = row.OauthAccessExpiresAt.Time
	}
	return session, nil
}

func (a serviceTokens) Save(ctx context.Context, userID uuid.UUID, session oauthSession) error {
	return a.svc.storage.Users().SaveOAuthTokens(ctx, repo_users.SaveOAuthTokensParams{
		ID: userID,
		OauthAccessToken: pgtype.Text{
			String: session.Access,
			Valid:  session.Access != "",
		},
		OauthRefreshToken: pgtype.Text{
			String: session.Refresh,
			Valid:  session.Refresh != "",
		},
		OauthAccessExpiresAt: pgtypeutils.EncodeTime(session.ExpiresAt),
	})
}

func (a serviceTokens) Clear(ctx context.Context, userID uuid.UUID) error {
	return a.svc.storage.Users().ClearOAuthTokens(ctx, userID)
}
