package auth

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/notify"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_personal_access_tokens"
	"github.com/dv-net/dv-merchant/internal/tools"
	"github.com/dv-net/dv-merchant/pkg/key_value"
	"github.com/dv-net/dv-merchant/pkg/otp"

	"github.com/jackc/pgx/v5"
)

const (
	tokenTypeUser           = "user"
	tokenNameAuth           = "AuthToken"
	tokenNamePasswordChange = "PasswordChangeToken"

	defaultPasswordChangeTokenTTL    = 15 * time.Minute
	passwordChangeCodeResendCooldown = 60 * time.Second
)

var (
	ErrPasswordChangeCodeCooldown = errors.New("password change code was sent recently")
	ErrPasswordReused             = errors.New("new password must differ from the current one")
	ErrPasswordMismatch           = errors.New("password confirmation mismatch")
)

// LoginResult is a login result. When PasswordExpired is set, Token is a restricted
// password change token and not a session token.
type LoginResult struct {
	Token           *Token
	PasswordExpired bool
}

type ChangeExpiredPasswordDTO struct {
	Code                 int
	Password             string
	PasswordConfirmation string
}

func passwordChangeOTPPurpose(usr *models.User) string {
	return "password_expired:" + usr.ID.String()
}

func passwordChangeCooldownKey(usr *models.User) string {
	return "password_expired_cooldown:" + usr.ID.String()
}

func isPasswordExpired(usr *models.User, maxAge time.Duration, now time.Time) bool {
	if !usr.PasswordChangedAt.Valid {
		return true
	}
	if maxAge <= 0 {
		return false
	}
	return now.Sub(usr.PasswordChangedAt.Time) > maxAge
}

func (s *Service) passwordChangeTokenTTL() time.Duration {
	if s.cfg != nil && s.cfg.Auth.PasswordChangeTokenTTL > 0 {
		return s.cfg.Auth.PasswordChangeTokenTTL
	}
	return defaultPasswordChangeTokenTTL
}

func (s *Service) passwordMaxAge() time.Duration {
	if s.cfg == nil {
		return 0
	}
	return s.cfg.Auth.PasswordMaxAge
}

func (s *Service) GetUserByPasswordChangeToken(ctx context.Context, hashedToken string) (*models.User, error) {
	return s.getUserByTokenName(ctx, hashedToken, tokenNamePasswordChange)
}

func (s *Service) SendPasswordChangeCode(ctx context.Context, usr *models.User) error {
	if err := s.storage.KeyValue().IncrementCounterWithLimit(ctx, passwordChangeCooldownKey(usr), 1,
		passwordChangeCodeResendCooldown); err != nil {
		if errors.Is(err, key_value.ErrCounterLimitExceeded) {
			return ErrPasswordChangeCodeCooldown
		}
		return fmt.Errorf("check password change code cooldown: %w", err)
	}

	code, err := s.otpService.InitCode(ctx, "", passwordChangeOTPPurpose(usr))
	if err != nil {
		return fmt.Errorf("init password change code: %w", err)
	}

	go s.notifyService.SendUser(ctx, models.NotificationTypeUserForgotPassword, usr, &notify.UserForgotPassword{
		Language: usr.Language,
		Code:     strconv.Itoa(code),
	}, &models.NotificationArgs{UserID: &usr.ID})

	return nil
}

func (s *Service) ChangeExpiredPassword(ctx context.Context, usr *models.User, dto ChangeExpiredPasswordDTO) (*Token, error) {
	if dto.Password != dto.PasswordConfirmation {
		return nil, ErrPasswordMismatch
	}
	if tools.CheckPasswordHash(dto.Password, usr.Password) {
		return nil, ErrPasswordReused
	}

	if err := s.otpService.VerifyCode(ctx, dto.Code, "", passwordChangeOTPPurpose(usr)); err != nil {
		if errors.Is(err, otp.ErrTooManyAttempts) {
			return nil, err
		}
		return nil, ErrInvalidOTPCode
	}

	var token *Token
	err := repos.BeginTxFunc(ctx, s.storage.PSQLConn(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := s.userCredsService.ChangeUserPassword(ctx, usr.ID, dto.Password, repos.WithTx(tx)); err != nil {
			return err
		}

		if err := s.storage.PersonalAccessToken(repos.WithTx(tx)).DeleteByUserAndName(ctx, repo_personal_access_tokens.DeleteByUserAndNameParams{
			TokenableID: usr.ID,
			Name:        tokenNamePasswordChange,
		}); err != nil {
			return fmt.Errorf("revoke password change tokens: %w", err)
		}

		var err error
		token, err = s.createNewToken(ctx, tokenTypeUser, usr.ID, tokenNameAuth, new(time.Now().Add(userTokenTTL)), repos.WithTx(tx))
		return err
	})
	if err != nil {
		return nil, err
	}

	go s.notifyService.SendUser(ctx, models.NotificationTypeUserPasswordChanged, usr, &notify.UserPasswordChanged{
		Language: usr.Language,
	}, &models.NotificationArgs{UserID: &usr.ID})

	return token, nil
}
