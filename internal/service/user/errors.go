package user

import "errors"

var (
	ErrOwnerIDIsNotSet             = errors.New("owner ID is not set")
	ErrClientIDNotFound            = errors.New("client ID not found")
	ErrAdminSecretNotFound         = errors.New("dvadmin secret not found")
	ErrTwoFactorAuthIsNotConfirmed = errors.New("two-factor auth data has not been confirmed")
	ErrInvalidOTP                  = errors.New("invalid otp")
	ErrCloudNotLinked              = errors.New("cloud account is not linked")
	ErrCloudUnavailable            = errors.New("cloud account is unavailable")
	ErrInvalidCloudEmail           = errors.New("invalid email")
	ErrInvalidCloudCode            = errors.New("invalid or expired code")
	ErrCloudCodeRateLimited        = errors.New("too many code requests")
)
