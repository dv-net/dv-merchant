package user

import (
	"context"
	"testing"
	"time"

	"github.com/casbin/casbin/v2"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/permission"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_users"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

func TestCloudAccessForMail(t *testing.T) {
	now := time.Now()
	onlyID := uuid.New()
	earlyID := uuid.New()
	lateID := uuid.New()
	plainID := uuid.New()
	otherID := uuid.New()

	onlyAccess := unsignedJWT(now.Add(time.Hour).Unix())
	earlyAccess := unsignedJWT(now.Add(2 * time.Hour).Unix())
	lateAccess := unsignedJWT(now.Add(3 * time.Hour).Unix())
	hiddenAccess := unsignedJWT(now.Add(4 * time.Hour).Unix())

	tests := []struct {
		name    string
		roots   []string
		users   map[uuid.UUID]*models.User
		tokens  map[uuid.UUID]oauthSession
		want    string
		wantErr error
	}{
		{
			name:  "one root linked",
			roots: []string{onlyID.String()},
			users: map[uuid.UUID]*models.User{
				onlyID: mailUser(onlyID, now.Add(-time.Hour), "refresh-only"),
			},
			tokens: map[uuid.UUID]oauthSession{
				onlyID: {Access: onlyAccess, Refresh: "refresh-only"},
			},
			want: onlyAccess,
		},
		{
			name:  "two roots use earliest",
			roots: []string{lateID.String(), earlyID.String()},
			users: map[uuid.UUID]*models.User{
				lateID:  mailUser(lateID, now.Add(-time.Hour), "refresh-late"),
				earlyID: mailUser(earlyID, now.Add(-48*time.Hour), "refresh-early"),
			},
			tokens: map[uuid.UUID]oauthSession{
				lateID:  {Access: lateAccess, Refresh: "refresh-late"},
				earlyID: {Access: earlyAccess, Refresh: "refresh-early"},
			},
			want: earlyAccess,
		},
		{
			name:  "root without refresh",
			roots: []string{plainID.String()},
			users: map[uuid.UUID]*models.User{
				plainID: mailUser(plainID, now, ""),
			},
			tokens: map[uuid.UUID]oauthSession{
				plainID: {Access: hiddenAccess, Refresh: "should-not-use"},
			},
			wantErr: ErrCloudNotLinked,
		},
		{
			name:  "only non-root linked",
			roots: []string{plainID.String()},
			users: map[uuid.UUID]*models.User{
				plainID: mailUser(plainID, now, ""),
				otherID: mailUser(otherID, now.Add(-72*time.Hour), "refresh-other"),
			},
			tokens: map[uuid.UUID]oauthSession{
				otherID: {Access: hiddenAccess, Refresh: "refresh-other"},
			},
			wantErr: ErrCloudNotLinked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := testCloudService(&fakeIdentity{}, &memInstall{}, &memTokens{byUser: tt.tokens}, &recordingAdmin{})
			svc.permissionService = roleStub{roots: tt.roots}
			svc.storage = &mailUserStorage{users: tt.users}

			got, err := svc.CloudAccessForMail(context.Background())
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

type mailUserStorage struct {
	storage.IStorage
	users map[uuid.UUID]*models.User
}

func (s *mailUserStorage) Users(...repos.Option) repo_users.ICustomQuerier {
	return mailUserQuerier{users: s.users}
}

type mailUserQuerier struct {
	repo_users.ICustomQuerier
	users map[uuid.UUID]*models.User
}

func (q mailUserQuerier) GetByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	user, ok := q.users[id]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return user, nil
}

func mailUser(id uuid.UUID, created time.Time, refresh string) *models.User {
	return &models.User{
		ID:        id,
		CreatedAt: pgtype.Timestamp{Time: created, Valid: true},
		OauthRefreshToken: pgtype.Text{
			String: refresh,
			Valid:  refresh != "",
		},
	}
}

type roleStub struct {
	roots []string
	roles map[string][]models.UserRole
}

func (roleStub) ClearPolicy()                         {}
func (roleStub) LoadPolicies(string) error            { return nil }
func (roleStub) AllUsers() ([]string, error)          { return nil, nil }
func (roleStub) AllRoles() ([]models.UserRole, error) { return nil, nil }
func (r roleStub) UserRoles(id string) ([]models.UserRole, error) {
	return r.roles[id], nil
}

func (r roleStub) RoleUsers(role models.UserRole) ([]string, error) {
	if role != models.UserRoleRoot {
		return nil, nil
	}
	return r.roots, nil
}

func (roleStub) AddUserRole(string, models.UserRole) (bool, error)    { return false, nil }
func (roleStub) DeleteUserRole(string, models.UserRole) (bool, error) { return false, nil }
func (roleStub) FiberMiddleware(...models.UserRole) fiber.Handler     { return nil }
func (roleStub) Enforcer() *casbin.Enforcer                           { return nil }
func (roleStub) IsRoot(string) (bool, error)                          { return false, nil }

var _ permission.IPermission = roleStub{}
