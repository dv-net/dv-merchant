package dvadmin_response

import (
	"github.com/shopspring/decimal"
)

type AuthLinkResponse struct {
	Link string `json:"link"`
} //	@name	AuthLinkResponse

type TopUpAddress struct {
	CurrencyID string `json:"currency_id"`
	Blockchain string `json:"blockchain"`
	Address    string `json:"address"`
} //	@name	TopUpAddress

type OwnerData struct {
	IsAuthorized bool            `json:"is_authorized"`
	Balance      decimal.Decimal `json:"balance"`
	OwnerID      string          `json:"owner_id"`
	IdentityUUID string          `json:"identity_uuid"`
	Telegram     *string         `json:"telegram"`
} //	@name	OwnerData
