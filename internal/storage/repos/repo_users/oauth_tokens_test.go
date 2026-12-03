package repo_users

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSaveOAuthTokensClearsLegacyToken(t *testing.T) {
	require.Contains(t, saveOAuthTokens, "dvnet_token = NULL")
	require.False(t, strings.Contains(clearOAuthTokens, "dvnet_token"))
}
