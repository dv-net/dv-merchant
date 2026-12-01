package console_request

type CloudEmailCodeRequest struct {
	Email string `json:"email" validate:"required,email"`
} //	@name	CloudEmailCodeRequest

type CloudEmailCodeConfirmRequest struct {
	Email string `json:"email" validate:"required,email"`
	Code  string `json:"code" validate:"required"`
} //	@name	CloudEmailCodeConfirmRequest
