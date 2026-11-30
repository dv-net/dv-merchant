package auth_request

type AuthRequest struct {
	Email      string `db:"email" json:"email" validate:"required,email"`
	Password   string `db:"password" json:"password" validate:"required,min=8,max=32"`
	RememberMe bool   `db:"remember" json:"remember_me"`
} //	@name	AuthRequest

type ChangeExpiredPasswordRequest struct {
	Code                 int    `json:"code" validate:"required,numeric"`
	Password             string `json:"password" format:"password" validate:"required,eqfield=PasswordConfirmation,min=8,max=32"`
	PasswordConfirmation string `json:"password_confirmation" format:"password" validate:"required,eqfield=Password,min=8,max=32"`
} //	@name	ChangeExpiredPasswordRequest
