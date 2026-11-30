package handlers

import (
	"errors"

	"github.com/dv-net/dv-merchant/internal/delivery/http/request/auth_request"
	"github.com/dv-net/dv-merchant/internal/delivery/http/responses/auth_response"
	"github.com/dv-net/dv-merchant/internal/delivery/middleware"
	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/auth"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/dv-net/dv-merchant/internal/tools/response"
	"github.com/dv-net/dv-merchant/pkg/otp"

	"github.com/gofiber/fiber/v3"
)

func loadPasswordChangeUser(c fiber.Ctx) (*models.User, error) {
	usr, ok := c.Locals(middleware.PasswordChangeUserLocal).(*models.User)
	if !ok || usr == nil {
		return nil, apierror.New().AddError(fiber.ErrUnauthorized).SetHttpCode(fiber.StatusUnauthorized)
	}
	return usr, nil
}

// passwordExpiredSendCode sends a confirmation code for the change of an expired password to the user email
//
//	@Summary		Send code to change expired password
//	@Description	Requires the restricted token returned by login with password_expired=true
//	@Tags			Auth
//	@Produce		json
//	@Success		200	{object}	response.Result[string]
//	@Failure		401	{object}	apierror.Errors
//	@Failure		429	{object}	apierror.Errors
//	@Router			/v1/dv-admin/auth/password-expired/send-code [post]
//	@Security		BearerAuth
func (h *Handler) passwordExpiredSendCode(c fiber.Ctx) error {
	usr, err := loadPasswordChangeUser(c)
	if err != nil {
		return err
	}

	if err := h.services.AuthService.SendPasswordChangeCode(c.Context(), usr); err != nil {
		if errors.Is(err, auth.ErrPasswordChangeCodeCooldown) {
			return apierror.New().AddError(err).SetHttpCode(fiber.StatusTooManyRequests)
		}
		h.logger.Errorw("send password change code", "error", err, "user_id", usr.ID)
		return apierror.New().AddError(errors.New("failed to send code")).SetHttpCode(fiber.StatusInternalServerError)
	}

	return c.JSON(response.OkByMessage("ok"))
}

// passwordExpiredChange changes an expired password and returns a regular session token
//
//	@Summary		Change expired password
//	@Description	Requires the restricted token returned by login with password_expired=true and the code sent to the email. All previous user tokens are revoked.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		auth_request.ChangeExpiredPasswordRequest	true	"Code and new password"
//	@Success		200		{object}	response.Result[auth_response.AuthResponse]
//	@Failure		400		{object}	apierror.Errors
//	@Failure		401		{object}	apierror.Errors
//	@Failure		429		{object}	apierror.Errors
//	@Router			/v1/dv-admin/auth/password-expired/change [post]
//	@Security		BearerAuth
func (h *Handler) passwordExpiredChange(c fiber.Ctx) error {
	usr, err := loadPasswordChangeUser(c)
	if err != nil {
		return err
	}

	req := &auth_request.ChangeExpiredPasswordRequest{}
	if err := c.Bind().Body(req); err != nil {
		return err
	}

	token, err := h.services.AuthService.ChangeExpiredPassword(c.Context(), usr, auth.ChangeExpiredPasswordDTO{
		Code:                 req.Code,
		Password:             req.Password,
		PasswordConfirmation: req.PasswordConfirmation,
	})
	switch {
	case err == nil:
	case errors.Is(err, otp.ErrTooManyAttempts):
		return apierror.New().AddError(err).SetHttpCode(fiber.StatusTooManyRequests)
	case errors.Is(err, auth.ErrInvalidOTPCode),
		errors.Is(err, auth.ErrPasswordReused),
		errors.Is(err, auth.ErrPasswordMismatch):
		return apierror.New().AddError(err).SetHttpCode(fiber.StatusBadRequest)
	default:
		h.logger.Errorw("change expired password", "error", err, "user_id", usr.ID)
		return apierror.New().AddError(errors.New("failed to change password")).SetHttpCode(fiber.StatusInternalServerError)
	}

	return c.JSON(response.OkByData(auth_response.AuthResponse{
		Token: token.FullToken,
	}))
}
