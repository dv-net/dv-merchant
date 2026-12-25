package user

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/dv-net/dv-merchant/internal/config"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/permission"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_settings"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_users"
	"github.com/dv-net/dv-merchant/pkg/logger"
	"github.com/dv-net/dv-merchant/pkg/oauth"
	"github.com/dv-net/dv-merchant/pkg/pgtypeutils"
	"github.com/goccy/go-json"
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
	// advisoryLockWait bounds only the wait for pg_advisory_lock.
	advisoryLockWait = 5 * time.Second
)

type identityAPI interface {
	CreateInstallation(ctx context.Context) (oauth.InstallationClient, error)
	RequestEmailCode(ctx context.Context, email, clientUUID, clientSecret string) error
	ExchangeEmailCode(ctx context.Context, email, code, clientUUID, clientSecret string) (oauth.TokenPair, error)
	Refresh(ctx context.Context, refreshToken string) (oauth.TokenPair, error)
	CurrentUser(ctx context.Context, accessToken string) (oauth.User, error)
	RevokeSession(ctx context.Context, accessToken, sessionID string) error
	TopUpAddresses(ctx context.Context, accessToken string) ([]oauth.TopUpAddress, error)
}

// lockedDB is the one pool connection that holds the session advisory lock.
// SQL inside the lock must use this connection and no other.
type lockedDB interface {
	repo_settings.DBTX
	repos.DBTx
}

var _ lockedDB = (*pgxpool.Conn)(nil)

type advisoryLocker interface {
	WithLock(ctx context.Context, key int64, fn func(context.Context, lockedDB) error) error
}

type installState int

const (
	installMissing installState = iota
	installReady
	installIncomplete
)

type installationStore interface {
	Load(ctx context.Context, conn lockedDB) (clientUUID, clientSecret string, state installState, err error)
	Save(ctx context.Context, conn lockedDB, clientUUID, clientSecret string) error
}

type oauthSession struct {
	Access    string
	Refresh   string
	ExpiresAt time.Time
}

type oauthTokenStore interface {
	Get(ctx context.Context, conn lockedDB, userID uuid.UUID) (oauthSession, error)
	Save(ctx context.Context, conn lockedDB, userID uuid.UUID, session oauthSession) error
	Clear(ctx context.Context, conn lockedDB, userID uuid.UUID) error
}

var _ identityAPI = (*oauth.Client)(nil)

// CloudAccount loads cloud access tokens for the installation.
type CloudAccount struct {
	cfg               *config.Config
	storage           storage.IStorage
	logger            logger.Logger
	permissionService permission.IPermission
	settingsService   setting.ISettingService
	identity          identityAPI
	locks             advisoryLocker
	install           installationStore
	tokens            oauthTokenStore
	clock             func() time.Time
}

// NewCloudAccount prepares cloud account token loading for the installation.
func NewCloudAccount(
	cfg *config.Config,
	storage storage.IStorage,
	permissionService permission.IPermission,
	settingsService setting.ISettingService,
	log logger.Logger,
) *CloudAccount {
	account := &CloudAccount{
		cfg:               cfg,
		storage:           storage,
		permissionService: permissionService,
		settingsService:   settingsService,
		logger:            log,
	}
	account.init()
	return account
}

func (a *CloudAccount) init() {
	var baseURL string
	var timeout time.Duration
	if a.cfg != nil {
		baseURL = a.cfg.Oauth.BaseURL
		timeout = a.cfg.HTTP.ReadTimeout
	}
	a.identity = oauth.New(baseURL, timeout)
	if a.storage != nil {
		a.locks = pgAdvisoryLocker{pool: a.storage.PSQLConn()}
	}
	a.install = serviceInstallation{account: a}
	a.tokens = serviceTokens{account: a}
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
	// The code is single-use, so it is spent only once the lock needed to store its tokens is held.
	return s.locked(ctx, userRefreshLockKey(user.ID), func(ctx context.Context, conn lockedDB) error {
		pair, err := s.identity.ExchangeEmailCode(ctx, email, code, clientUUID, secret)
		if err != nil {
			var status *oauth.StatusError
			if errors.As(err, &status) && status.Status == http.StatusUnprocessableEntity {
				return ErrInvalidCloudCode
			}
			s.logCloud("confirm cloud email code", err)
			return ErrCloudUnavailable
		}
		if err = s.tokens.Save(ctx, conn, user.ID, s.sessionFromPair(pair)); err != nil {
			s.logCloud("store cloud session", err)
			return ErrCloudUnavailable
		}
		return nil
	})
}

// UnlinkCloudAccount revokes this installation's identity session and drops the local tokens.
// Other identity sessions and the installation client stay in place.
func (s *Service) UnlinkCloudAccount(ctx context.Context, user *models.User) error {
	if user == nil {
		return ErrCloudUnavailable
	}
	return s.locked(ctx, userRefreshLockKey(user.ID), func(ctx context.Context, conn lockedDB) error {
		session, err := s.tokens.Get(ctx, conn, user.ID)
		if err != nil {
			s.logCloud("load cloud session", err)
			return ErrCloudUnavailable
		}
		if session.Access == "" && session.Refresh == "" {
			return nil
		}

		usable := accessStillValid(session.Access, session.ExpiresAt, s.currentTime())
		if sessionID, ok := oauthSessionID(session.Access); ok && usable {
			return s.revokeAndClear(ctx, conn, user.ID, session.Access, sessionID, session.Refresh, false)
		}
		if session.Refresh == "" {
			if usable {
				s.logCloud("revoke cloud session", errors.New("access token has no session id"))
				return ErrCloudUnavailable
			}
			return s.clearCloudSession(ctx, conn, user.ID)
		}

		// Persisted before revoke: a failed revoke must still leave the rotated refresh token.
		updated, err := s.rotateSession(ctx, conn, user.ID, session.Refresh)
		if err != nil {
			if errors.Is(err, ErrCloudNotLinked) {
				if usable {
					s.logCloud("revoke cloud session", err)
					return ErrCloudUnavailable
				}
				return s.clearCloudSession(ctx, conn, user.ID)
			}
			return err
		}
		sessionID, ok := oauthSessionID(updated.Access)
		if !ok {
			s.logCloud("revoke cloud session", errors.New("access token has no session id"))
			return ErrCloudUnavailable
		}
		return s.revokeAndClear(ctx, conn, user.ID, updated.Access, sessionID, updated.Refresh, true)
	})
}

// revokeAndClear deletes the identity session and then the local tokens.
// A 401 on an access token that was not just issued is checked with refresh before the local tokens are dropped.
func (s *Service) revokeAndClear(ctx context.Context, conn lockedDB, userID uuid.UUID, access, sessionID, refresh string, refreshed bool) error {
	err := s.identity.RevokeSession(ctx, access, sessionID)
	if err == nil {
		return s.clearCloudSession(ctx, conn, userID)
	}
	if !identityUnauthorized(err) {
		s.logCloud("revoke cloud session", err)
		return ErrCloudUnavailable
	}
	if refreshed || refresh == "" {
		return s.clearCloudSession(ctx, conn, userID)
	}

	updated, err := s.rotateSession(ctx, conn, userID, refresh)
	if err != nil {
		if errors.Is(err, ErrCloudNotLinked) {
			return s.clearCloudSession(ctx, conn, userID)
		}
		return err
	}
	sessionID, ok := oauthSessionID(updated.Access)
	if !ok {
		s.logCloud("revoke cloud session", errors.New("access token has no session id"))
		return ErrCloudUnavailable
	}
	if err = s.identity.RevokeSession(ctx, updated.Access, sessionID); err != nil {
		if identityUnauthorized(err) {
			return s.clearCloudSession(ctx, conn, userID)
		}
		s.logCloud("revoke cloud session", err)
		return ErrCloudUnavailable
	}
	return s.clearCloudSession(ctx, conn, userID)
}

// rotateSession stores the identity refresh result. ErrCloudNotLinked means the refresh token was rejected.
func (a *CloudAccount) rotateSession(ctx context.Context, conn lockedDB, userID uuid.UUID, refreshToken string) (oauthSession, error) {
	pair, err := a.identity.Refresh(ctx, refreshToken)
	if err != nil {
		if identityUnauthorized(err) {
			return oauthSession{}, ErrCloudNotLinked
		}
		a.logCloud("refresh cloud session", err)
		return oauthSession{}, ErrCloudUnavailable
	}
	updated := a.sessionFromPair(pair)
	if err = a.tokens.Save(ctx, conn, userID, updated); err != nil {
		a.logCloud("store cloud session", err)
		return oauthSession{}, ErrCloudUnavailable
	}
	return updated, nil
}

func (a *CloudAccount) clearCloudSession(ctx context.Context, conn lockedDB, userID uuid.UUID) error {
	if err := a.tokens.Clear(ctx, conn, userID); err != nil {
		a.logCloud("clear cloud session", err)
		return ErrCloudUnavailable
	}
	return nil
}

// CloudAccessToken returns a fresh cloud OAuth access token for the user.
// It uses the same refresh path as other cloud calls.
func (s *Service) CloudAccessToken(ctx context.Context, user *models.User) (string, error) {
	if user == nil {
		return "", ErrCloudNotLinked
	}
	return s.cloudAccess(ctx, user.ID)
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

func (a *CloudAccount) cloudAccess(ctx context.Context, userID uuid.UUID) (string, error) {
	session, err := a.tokens.Get(ctx, nil, userID)
	if err != nil {
		a.logCloud("load cloud session", err)
		return "", ErrCloudUnavailable
	}
	if session.Refresh == "" {
		return "", ErrCloudNotLinked
	}
	if accessStillValid(session.Access, session.ExpiresAt, a.currentTime()) {
		return session.Access, nil
	}

	var token string
	err = a.locked(ctx, userRefreshLockKey(userID), func(ctx context.Context, conn lockedDB) error {
		session, err := a.tokens.Get(ctx, conn, userID)
		if err != nil {
			a.logCloud("load cloud session", err)
			return ErrCloudUnavailable
		}
		if session.Refresh == "" {
			return ErrCloudNotLinked
		}
		if accessStillValid(session.Access, session.ExpiresAt, a.currentTime()) {
			token = session.Access
			return nil
		}

		updated, err := a.rotateSession(ctx, conn, userID, session.Refresh)
		if err != nil {
			if errors.Is(err, ErrCloudNotLinked) {
				// The refresh token is already dead. A failed local clear is retried on the next read.
				_ = a.clearCloudSession(ctx, conn, userID)
				return ErrCloudNotLinked
			}
			return err
		}
		token = updated.Access
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// CloudAccessForMail returns a cloud access token for installation mail.
// The token belongs to the earliest root user that has a refresh token.
func (a *CloudAccount) CloudAccessForMail(ctx context.Context) (string, error) {
	if a.permissionService == nil {
		return "", ErrCloudUnavailable
	}

	ids, err := a.permissionService.RoleUsers(models.UserRoleRoot)
	if err != nil {
		a.logCloud("list root users", err)
		return "", ErrCloudUnavailable
	}

	var chosen *models.User
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil {
			a.logCloud("parse root user id", err)
			return "", ErrCloudUnavailable
		}
		user, err := a.userByID(ctx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			a.logCloud("load root user", err)
			return "", ErrCloudUnavailable
		}
		if user == nil || !user.OauthRefreshToken.Valid || user.OauthRefreshToken.String == "" {
			continue
		}
		if chosen == nil || userCreatedBefore(user, chosen) {
			chosen = user
		}
	}
	if chosen == nil {
		return "", ErrCloudNotLinked
	}
	return a.cloudAccess(ctx, chosen.ID)
}

func (a *CloudAccount) userByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	if a.storage == nil {
		return nil, errors.New("user storage is not configured")
	}
	return a.storage.Users().GetByID(ctx, id)
}

func userCreatedBefore(left, right *models.User) bool {
	var leftAt, rightAt time.Time
	if left.CreatedAt.Valid {
		leftAt = left.CreatedAt.Time
	}
	if right.CreatedAt.Valid {
		rightAt = right.CreatedAt.Time
	}
	return leftAt.Before(rightAt)
}

func (s *Service) ensureInstallation(ctx context.Context) (string, string, error) {
	clientUUID, secret, state, err := s.install.Load(ctx, nil)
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
	var saved bool
	err = s.locked(ctx, installationClientLockKey, func(ctx context.Context, conn lockedDB) error {
		clientUUID, secret, state, err := s.install.Load(ctx, conn)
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
		if err = s.install.Save(ctx, conn, created.UUID, created.Secret); err != nil {
			s.logCloud("installation client issued but not stored", redactSecret(err, created.Secret))
			return ErrCloudUnavailable
		}
		outUUID, outSecret = created.UUID, created.Secret
		saved = true
		return nil
	})
	if err != nil {
		return "", "", err
	}
	if saved {
		s.cacheInstallation(ctx, outUUID, outSecret)
	}
	return outUUID, outSecret, nil
}

func (s *Service) cacheInstallation(ctx context.Context, clientUUID, clientSecret string) {
	if s.settingsService == nil {
		return
	}
	if _, err := s.settingsService.SetRootSetting(ctx, setting.OAuthClientUUID, clientUUID); err != nil {
		s.logCloud("cloud client stored but not cached", redactSecret(err, clientSecret))
	}
	if _, err := s.settingsService.SetRootSetting(ctx, setting.OAuthClientSecret, clientSecret); err != nil {
		s.logCloud("cloud client stored but not cached", redactSecret(err, clientSecret))
	}
}

func (a *CloudAccount) locked(ctx context.Context, key int64, fn func(context.Context, lockedDB) error) error {
	if a.locks == nil {
		a.logCloud("cloud account lock", errors.New("lock is not configured"))
		return ErrCloudUnavailable
	}
	err := a.locks.WithLock(ctx, key, fn)
	if err == nil || isCloudSentinel(err) {
		return err
	}
	a.logCloud("cloud account lock", err)
	return ErrCloudUnavailable
}

func (a *CloudAccount) logCloud(message string, err error) {
	if a.logger == nil || err == nil {
		return
	}
	a.logger.Errorw(message, "error", err)
}

func (a *CloudAccount) currentTime() time.Time {
	if a.clock != nil {
		return a.clock()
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

type accessClaims struct {
	Exp int64  `json:"exp"`
	SID string `json:"sid"`
}

func accessClaimsOf(token string) (accessClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return accessClaims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return accessClaims{}, false
	}
	var claims accessClaims
	if err = json.Unmarshal(payload, &claims); err != nil {
		return accessClaims{}, false
	}
	return claims, true
}

func oauthSessionID(token string) (string, bool) {
	claims, ok := accessClaimsOf(token)
	if !ok {
		return "", false
	}
	id, err := uuid.Parse(claims.SID)
	if err != nil || id == uuid.Nil {
		return "", false
	}
	return id.String(), true
}

func jwtExpiry(token string) (time.Time, bool) {
	claims, ok := accessClaimsOf(token)
	if !ok || claims.Exp == 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Exp, 0), true
}

func (a *CloudAccount) sessionFromPair(pair oauth.TokenPair) oauthSession {
	expires := a.currentTime().Add(fallbackAccessTTL)
	if exp, ok := jwtExpiry(pair.AccessToken); ok {
		expires = exp
	}
	return oauthSession{
		Access:    pair.AccessToken,
		Refresh:   pair.RefreshToken,
		ExpiresAt: expires,
	}
}

func identityUnauthorized(err error) bool {
	var status *oauth.StatusError
	return errors.As(err, &status) && status.Status == http.StatusUnauthorized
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

func (l pgAdvisoryLocker) WithLock(ctx context.Context, key int64, fn func(context.Context, lockedDB) error) error {
	if l.pool == nil {
		return errors.New("database pool is not configured")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	// Bound only the lock wait. The callback keeps the caller's context so an
	// identity HTTP call is not cut short by this timeout.
	waitCtx, cancel := context.WithTimeout(ctx, advisoryLockWait)
	defer cancel()
	if _, err = conn.Exec(waitCtx, "SELECT pg_advisory_lock($1)", key); err != nil {
		return err
	}
	cancel()

	// The caller context may already be cancelled; the session lock still has to be released.
	unlockCtx := context.WithoutCancel(ctx)
	defer func() {
		if _, unlockErr := conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", key); unlockErr != nil {
			// A failed unlock must not return the session to the pool still holding the lock.
			_ = conn.Conn().Close(unlockCtx)
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	return fn(ctx, conn)
}

type serviceInstallation struct {
	account *CloudAccount
}

func (a serviceInstallation) Load(ctx context.Context, conn lockedDB) (string, string, installState, error) {
	clientUUID, uuidRow, err := a.one(ctx, conn, setting.OAuthClientUUID)
	if err != nil {
		return "", "", installMissing, err
	}
	clientSecret, secretRow, err := a.one(ctx, conn, setting.OAuthClientSecret)
	if err != nil {
		return "", "", installMissing, err
	}
	return clientUUID, clientSecret, classifyInstall(clientUUID, clientSecret, uuidRow, secretRow), nil
}

func (a serviceInstallation) one(ctx context.Context, conn lockedDB, name string) (string, bool, error) {
	var row *models.Setting
	var err error
	if conn != nil {
		row, err = repo_settings.New(conn).GetByName(ctx, name)
	} else {
		row, err = a.account.settingsService.GetRootSetting(ctx, name)
	}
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

func (a serviceInstallation) Save(ctx context.Context, conn lockedDB, clientUUID, clientSecret string) error {
	if conn == nil {
		return errors.New("installation client save requires the locked connection")
	}
	return repos.BeginTxFunc(ctx, conn, pgx.TxOptions{}, func(tx pgx.Tx) error {
		store := repo_settings.New(tx)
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
}

func redactSecret(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "[redacted]"))
}

type serviceTokens struct {
	account *CloudAccount
}

func (a serviceTokens) Get(ctx context.Context, conn lockedDB, userID uuid.UUID) (oauthSession, error) {
	row, err := a.querier(conn).GetOAuthTokens(ctx, userID)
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

func (a serviceTokens) Save(ctx context.Context, conn lockedDB, userID uuid.UUID, session oauthSession) error {
	return a.querier(conn).SaveOAuthTokens(ctx, repo_users.SaveOAuthTokensParams{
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

func (a serviceTokens) Clear(ctx context.Context, conn lockedDB, userID uuid.UUID) error {
	return a.querier(conn).ClearOAuthTokens(ctx, userID)
}

func (a serviceTokens) querier(conn lockedDB) repo_users.Querier {
	if conn != nil {
		return repo_users.New(conn)
	}
	return a.account.storage.Users()
}
