package converters

import (
	"github.com/dv-net/dv-merchant/internal/delivery/http/responses/dvadmin_response"
	"github.com/dv-net/dv-merchant/internal/service/user"
)

func FromAdminOwnerDataToResponse(dto user.OwnerData) dvadmin_response.OwnerData {
	return dvadmin_response.OwnerData{
		IsAuthorized: dto.IsAuthorized,
		Balance:      dto.Balance,
		Telegram:     dto.Telegram,
		OwnerID:      dto.OwnerID,
		IdentityUUID: dto.IdentityUUID,
	}
}

func FromTopUpAddressesToResponse(rows []user.TopUpAddress) []dvadmin_response.TopUpAddress {
	addresses := make([]dvadmin_response.TopUpAddress, 0, len(rows))
	for _, row := range rows {
		addresses = append(addresses, dvadmin_response.TopUpAddress{
			CurrencyID: row.CurrencyID,
			Blockchain: row.Blockchain,
			Address:    row.Address,
		})
	}
	return addresses
}
