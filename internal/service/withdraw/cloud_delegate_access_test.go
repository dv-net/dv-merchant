package withdraw

import (
	"context"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/service/processing"
	"github.com/dv-net/dv-merchant/internal/service/setting"
	"github.com/dv-net/dv-merchant/internal/service/user"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type stubCloudTokens struct {
	token string
	err   error
	calls int
}

func (s *stubCloudTokens) CloudAccessToken(context.Context, *models.User) (string, error) {
	s.calls++
	return s.token, s.err
}

func TestAttachCloudDelegateAccess(t *testing.T) {
	account := &models.User{ID: uuid.New()}
	cloud := string(setting.TransferByCloudDelegate)
	burn := string(setting.TransferByBurnTRX)

	tests := []struct {
		name      string
		kind      *string
		tokens    *stubCloudTokens
		wantToken string
		wantErr   error
		wantCalls int
	}{
		{
			name:      "cloud delegate uses a fresh token",
			kind:      &cloud,
			tokens:    &stubCloudTokens{token: "access-token"},
			wantToken: "access-token",
			wantCalls: 1,
		},
		{
			name:      "burn does not load a token",
			kind:      &burn,
			tokens:    &stubCloudTokens{token: "access-token"},
			wantCalls: 0,
		},
		{
			name:      "missing kind does not load a token",
			tokens:    &stubCloudTokens{token: "access-token"},
			wantCalls: 0,
		},
		{
			name:      "unlinked cloud account fails the withdrawal",
			kind:      &cloud,
			tokens:    &stubCloudTokens{err: user.ErrCloudNotLinked},
			wantErr:   user.ErrCloudNotLinked,
			wantCalls: 1,
		},
		{
			name:      "empty token is treated as not linked",
			kind:      &cloud,
			tokens:    &stubCloudTokens{},
			wantErr:   user.ErrCloudNotLinked,
			wantCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &service{cloudTokens: tt.tokens}
			params := &processing.FundsWithdrawalParams{Kind: tt.kind}

			err := svc.attachCloudDelegateAccess(context.Background(), account, params)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantToken, params.AccessToken)
			require.Equal(t, tt.wantCalls, tt.tokens.calls)
		})
	}
}
