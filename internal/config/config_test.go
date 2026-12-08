package config

import (
	"testing"

	"github.com/dv-net/xconfig"
	"github.com/dv-net/xconfig/plugins/defaults"
	"github.com/stretchr/testify/require"
)

func TestNotificationGatewayBaseURLDefaultsToGateway(t *testing.T) {
	var gateway NotificationGatewayConfig
	loaded, err := xconfig.Custom(&gateway, defaults.New())
	require.NoError(t, err)
	require.NoError(t, loaded.Parse())

	var admin AdminConfig
	loaded, err = xconfig.Custom(&admin, defaults.New())
	require.NoError(t, err)
	require.NoError(t, loaded.Parse())

	require.Equal(t, "https://gw.dv.net/notifications", gateway.BaseURL)
	require.Equal(t, "https://api.dv.net/", admin.BaseURL)
	require.NotEqual(t, admin.BaseURL, gateway.BaseURL)
}
