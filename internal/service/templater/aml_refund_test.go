package templater

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAssembleEmail_AMLRefund(t *testing.T) {
	svc := newTestService(t)

	newPayload := func(refundURL string) *AMLRefundPayload {
		return &AMLRefundPayload{
			BasePayload:     BasePayload{UserEmail: "payer@example.com", Language: "ru"},
			UsdAmount:       "$34",
			TokenSymbol:     "USDT",
			Blockchain:      "tron",
			BlockchainName:  "TRON",
			PaymentDate:     "2026-12-15 14:32:00",
			Timezone:        "UTC",
			TransactionHash: "0xabc123",
			RiskLevel:       "high",
			BlockReasons: []DepositAMLBlockReasonView{
				{IsTotalRiskScore: true, Value: "87"},
				{IsRiskLevel: true, Value: "3"},
				{IsSignal: true, SignalLabel: "Sanctions", Value: "28"},
				{IsSignal: true, Value: "5"},
			},
			RefundURL:   refundURL,
			StorageDays: "90",
			DaysLeft:    "84",
		}
	}

	const refundURL = "https://pay.example.com/pay/wallet/1"

	body, err := svc.AssembleEmail(newPayload(refundURL))
	require.NoError(t, err)
	out := body.String()
	for _, want := range []string{
		"Subject: Заберите ваши средства, заблокированные AML",
		"Ваш платёж на $34 в USDT (TRON)",
		"0xabc123",
		"Общая оценка риска (87), Уровень риска: Высокий, Sanctions (28), Другое (5)",
		"90",
		"84",
		`href="` + refundURL + `"`,
		"Вернуть платёж",
	} {
		require.Contains(t, out, want)
	}
	require.NotContains(t, out, "{{")

	body, err = svc.AssembleEmail(newPayload(""))
	require.NoError(t, err)
	require.NotContains(t, body.String(), "Вернуть платёж", "no button without the link")
	require.Contains(t, body.String(), "перейдите на платёжную форму")
}
