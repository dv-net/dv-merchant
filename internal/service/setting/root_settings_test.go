package setting

import (
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"

	"github.com/stretchr/testify/require"
)

func TestPrepareSettingsList_HidesSensitive(t *testing.T) {
	list := (&Service{}).prepareSettingsList([]*models.Setting{{Name: SignerIdentityPublicKey, Value: "ab"}}, true)

	names := make([]string, 0, len(list))
	for _, item := range list {
		names = append(names, item.Name)
	}
	require.Contains(t, names, MerchantDomain)
	for _, name := range SensitiveSettings {
		require.NotContains(t, names, name)
	}
	require.Contains(t, SensitiveSettings, SignerIdentityPublicKey)
}
