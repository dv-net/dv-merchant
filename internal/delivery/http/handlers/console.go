package handlers

import (
	"errors"
	"net/http"

	"github.com/dv-net/dv-merchant/internal/delivery/http/request/console_request"
	"github.com/dv-net/dv-merchant/internal/delivery/http/responses/dvadmin_response"
	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/dv-net/dv-merchant/internal/tools/converters"
	"github.com/dv-net/dv-merchant/internal/tools/response"
	"github.com/gofiber/fiber/v3"
)

// getDvnetOwnerData is a function to get system info
//
//	@Summary		Get system information
//	@Description	Get system information about initialization, root user existence, registration status
//	@Tags			System
//	@Produce		json
//	@Success		200	{object}	response.Result[dvadmin_response.OwnerData]
//	@Failure		400	{object}	apierror.Errors	"Bad request"
//	@Router			/v1/dv-admin/console/owner-data [get]
func (h *Handler) getDvnetOwnerData(c fiber.Ctx) error {
	user, err := loadAuthUser(c)
	if err != nil {
		return err
	}

	data, err := h.services.UserService.GetOwnerData(c.Context(), user)
	if err != nil {
		return apierror.New().AddError(err).SetHttpCode(http.StatusBadRequest)
	}

	resp := converters.FromAdminOwnerDataToResponse(data)
	return c.JSON(response.OkByData(resp))
}

// getTopUpAddresses returns the current user's balance top-up addresses.
//
//	@Summary		Get balance top-up addresses
//	@Description	Reads the linked identity account wallet from the gateway. The list is not stored. Call this when the user is about to top up, not on the account card refresh
//	@Tags			DVnet
//	@Produce		json
//	@Success		200	{object}	response.Result[[]dvadmin_response.TopUpAddress]
//	@Failure		400	{object}	apierror.Errors	"Account is not linked or the gateway did not answer"
//	@Router			/v1/dv-admin/console/top-up-addresses [get]
func (h *Handler) getTopUpAddresses(c fiber.Ctx) error {
	user, err := loadAuthUser(c)
	if err != nil {
		return err
	}

	addresses, err := h.services.UserService.GetTopUpAddresses(c.Context(), user)
	if err != nil {
		return cloudAccountError(err)
	}

	return c.JSON(response.OkByData(converters.FromTopUpAddressesToResponse(addresses)))
}

// getAuthLink is a function to get dvnet authorization link
//
//	@Summary		Get link for auth in dvnet
//	@Description	Get link for auth in dvnet
//	@Tags			DVnet
//	@Produce		json
//	@Success		200	{object}	response.Result[dvadmin_response.AuthLinkResponse]
//	@Failure		400	{object}	apierror.Errors	"Bad request"
//	@Router			/v1/dv-admin/console/auth-link [get]
func (h *Handler) getAuthLink(c fiber.Ctx) error {
	user, err := loadAuthUser(c)
	if err != nil {
		return err
	}

	link, err := h.services.UserService.InitOwnerRegistration(c.Context(), user)
	if err != nil {
		return apierror.New().AddError(err).SetHttpCode(fiber.StatusBadRequest)
	}

	return c.JSON(dvadmin_response.AuthLinkResponse{Link: link})
}

// requestCloudEmailCode asks the identity service to send a sign-in code.
//
//	@Summary		Request a cloud account code
//	@Description	Sends a one-time code to the email of the cloud account
//	@Tags			DVnet
//	@Accept			json
//	@Produce		json
//	@Param			request	body		console_request.CloudEmailCodeRequest	true	"Email"
//	@Success		200		{object}	response.Result[string]
//	@Failure		400		{object}	apierror.Errors
//	@Failure		429		{object}	apierror.Errors
//	@Router			/v1/dv-admin/console/cloud-account/request-code [post]
func (h *Handler) requestCloudEmailCode(c fiber.Ctx) error {
	user, err := loadAuthUser(c)
	if err != nil {
		return err
	}

	req := &console_request.CloudEmailCodeRequest{}
	if err = c.Bind().Body(req); err != nil {
		return apierror.New().AddError(errors.New("invalid request")).SetHttpCode(http.StatusBadRequest)
	}

	if err = h.services.UserService.RequestCloudEmailCode(c.Context(), user, req.Email); err != nil {
		return cloudAccountError(err)
	}
	return c.JSON(response.OkByMessage("ok"))
}

// confirmCloudEmailCode stores a cloud session for the local user.
//
//	@Summary		Confirm a cloud account code
//	@Description	Exchanges the email code and links the cloud account. Tokens are not returned
//	@Tags			DVnet
//	@Accept			json
//	@Produce		json
//	@Param			request	body		console_request.CloudEmailCodeConfirmRequest	true	"Email and code"
//	@Success		200		{object}	response.Result[string]
//	@Failure		400		{object}	apierror.Errors
//	@Failure		422		{object}	apierror.Errors
//	@Router			/v1/dv-admin/console/cloud-account/confirm [post]
func (h *Handler) confirmCloudEmailCode(c fiber.Ctx) error {
	user, err := loadAuthUser(c)
	if err != nil {
		return err
	}

	req := &console_request.CloudEmailCodeConfirmRequest{}
	if err = c.Bind().Body(req); err != nil {
		return apierror.New().AddError(errors.New("invalid request")).SetHttpCode(http.StatusBadRequest)
	}

	if err = h.services.UserService.ConfirmCloudEmailCode(c.Context(), user, req.Email, req.Code); err != nil {
		return cloudAccountError(err)
	}
	return c.JSON(response.OkByMessage("ok"))
}

// unlinkCloudAccount unlinks the cloud account from this installation.
//
//	@Summary		Unlink the cloud account
//	@Description	Revokes this installation's identity session and drops the local cloud tokens. Other identity sessions stay active
//	@Tags			DVnet
//	@Produce		json
//	@Success		200	{object}	response.Result[string]
//	@Failure		400	{object}	apierror.Errors
//	@Router			/v1/dv-admin/console/cloud-account/unlink [post]
func (h *Handler) unlinkCloudAccount(c fiber.Ctx) error {
	user, err := loadAuthUser(c)
	if err != nil {
		return err
	}
	if err = h.services.UserService.UnlinkCloudAccount(c.Context(), user); err != nil {
		return cloudAccountError(err)
	}
	return c.JSON(response.OkByMessage("ok"))
}

func cloudAccountError(err error) error {
	switch {
	case errors.Is(err, user.ErrInvalidCloudCode):
		return apierror.New().AddError(user.ErrInvalidCloudCode).SetHttpCode(http.StatusUnprocessableEntity)
	case errors.Is(err, user.ErrCloudCodeRateLimited):
		return apierror.New().AddError(user.ErrCloudCodeRateLimited).SetHttpCode(http.StatusTooManyRequests)
	case errors.Is(err, user.ErrInvalidCloudEmail):
		return apierror.New().AddError(user.ErrInvalidCloudEmail).SetHttpCode(http.StatusBadRequest)
	case errors.Is(err, user.ErrCloudUnavailable):
		return apierror.New().AddError(user.ErrCloudUnavailable).SetHttpCode(http.StatusBadRequest)
	case errors.Is(err, user.ErrCloudNotLinked):
		return apierror.New().AddError(user.ErrCloudNotLinked).SetHttpCode(http.StatusBadRequest)
	default:
		return apierror.New().AddError(errors.New("cloud account is unavailable")).SetHttpCode(http.StatusBadRequest)
	}
}

func (h *Handler) initConsoleRoutes(v3 fiber.Router) {
	public := v3.Group("/console")
	public.Get("/owner-data", h.getDvnetOwnerData)
	public.Get("/top-up-addresses", h.getTopUpAddresses)
	public.Get("/auth-link", h.getAuthLink)
	public.Post("/cloud-account/request-code", h.requestCloudEmailCode)
	public.Post("/cloud-account/confirm", h.confirmCloudEmailCode)
	public.Post("/cloud-account/unlink", h.unlinkCloudAccount)
}
