package templater

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAssembleEmail_EscapesPayloadValues(t *testing.T) {
	svc := newTestService(t)

	body, err := svc.AssembleEmail(&DepositAMLBlockedPayload{
		BasePayload:     BasePayload{UserEmail: "payer@example.com", Language: "en"},
		TokenSymbol:     "{{toAddress}}",
		TransactionHash: "{{{toAddress}}}",
		ToAddress:       `<a href="https://evil.example">x</a>`,
	})
	require.NoError(t, err)

	out := body.String()
	require.NotContains(t, out, `<a href="https://evil.example">`)
	require.Contains(t, out, "&lt;a href=")
	// values are not parsed as a template
	require.Contains(t, out, "{{toAddress}}")
	require.Contains(t, out, "{{{toAddress}}}")
}

func TestAssembleEmail_LocalizedPlaceholders(t *testing.T) {
	svc := newTestService(t)
	svc.localizationFiles["en"] = bytes.ReplaceAll(svc.localizationFiles["en"], []byte("{{InviteUserRole}}"), []byte("{{inviteUserRole}}"))

	for _, tt := range []struct{ name, role, want string }{
		{"value", "admin", "You have been invited to the role admin in our service"},
		{"html", "<b>admin</b>", "to the role &lt;b&gt;admin&lt;/b&gt; in our service"},
		{"placeholder", "{{inviteUserLink}}", "to the role {{inviteUserLink}} in our service"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body, err := svc.AssembleEmail(&UserInviteEmail{
				BasePayload:    BasePayload{UserEmail: "user@example.com", Language: "en"},
				InviteUserRole: tt.role,
				InviteUserLink: "https://merchant.example/invite",
			})
			require.NoError(t, err)
			require.Contains(t, body.String(), tt.want)
			require.Contains(t, body.String(), `href="https://merchant.example/invite"`)
		})
	}
}
