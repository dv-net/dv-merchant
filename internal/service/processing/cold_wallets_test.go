package processing

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	commonv1 "github.com/dv-net/dv-processing/api/processing/common/v1"

	"github.com/dv-net/dv-merchant/internal/models"
)

func TestAttachColdWalletsRequest(t *testing.T) {
	owner := uuid.New()

	t.Run("one blockchain goes in the single blockchain form", func(t *testing.T) {
		for _, params := range []AttachOwnerColdWalletsParams{
			{OwnerID: owner, TOTP: "123456", Blockchain: models.BlockchainTron, Addresses: []string{"T1"}},
			{OwnerID: owner, TOTP: "123456", Items: []ColdWalletsOfBlockchain{{Blockchain: models.BlockchainTron, Addresses: []string{"T1"}}}},
		} {
			req, err := attachColdWalletsRequest(params)
			require.NoError(t, err)
			require.Equal(t, owner.String(), req.GetOwnerId())
			require.Equal(t, "123456", req.GetTotp())
			require.Equal(t, commonv1.Blockchain_BLOCKCHAIN_TRON, req.GetBlockchain())
			require.Equal(t, []string{"T1"}, req.GetAddresses())
			require.Empty(t, req.GetItems())
		}
	})

	t.Run("several blockchains go in items", func(t *testing.T) {
		req, err := attachColdWalletsRequest(AttachOwnerColdWalletsParams{OwnerID: owner, TOTP: "123456", Items: []ColdWalletsOfBlockchain{
			{Blockchain: models.BlockchainArbitrum, Addresses: []string{"0xa"}},
			{Blockchain: models.BlockchainEthereum, Addresses: []string{"0xa", "0xb"}},
		}})
		require.NoError(t, err)
		require.Equal(t, commonv1.Blockchain_BLOCKCHAIN_UNSPECIFIED, req.GetBlockchain())
		require.Empty(t, req.GetAddresses())
		require.Len(t, req.GetItems(), 2)
		require.Equal(t, commonv1.Blockchain_BLOCKCHAIN_ARBITRUM, req.GetItems()[0].GetBlockchain())
		require.Equal(t, []string{"0xa"}, req.GetItems()[0].GetAddresses())
		require.Equal(t, commonv1.Blockchain_BLOCKCHAIN_ETHEREUM, req.GetItems()[1].GetBlockchain())
		require.Equal(t, []string{"0xa", "0xb"}, req.GetItems()[1].GetAddresses())
	})

	t.Run("an unknown blockchain is an error", func(t *testing.T) {
		_, err := attachColdWalletsRequest(AttachOwnerColdWalletsParams{OwnerID: owner, Blockchain: "nope"})
		require.Error(t, err)
	})
}
