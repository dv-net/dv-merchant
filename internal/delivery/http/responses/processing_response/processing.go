package processing_response

import "time"

type InitProcessingResponse struct {
	BaseURL             string `json:"base_url" format:"uri"`
	ProcessingClientID  string `json:"processing_client_id" format:"uuid"`
	ProcessingClientKey string `json:"processing_client_key"`
} //	@name	InitProcessingResponse

type ProcessingListResponse struct{} //	@name	ProcessingListResponse

type ProcessingWalletResponse struct{} //	@name	ProcessingWalletResponse

type CallbackURLResponse struct {
	CallbackURL string `json:"callback_url"`
} //	@name	CallbackURLResponse

type OwnerProcessingResponse struct {
	OwnerID string `json:"owner_id"`
} //	@name	OwnerProcessingResponse

// OwnerMnemonicResponse is the mnemonic generated for the root user, shown once. The user
// writes it down and types back the words at CheckPositions (1-based) to register.
type OwnerMnemonicResponse struct {
	Words          []string `json:"words"`
	CheckPositions []int    `json:"check_positions"`
	// IdentityFingerprint of the dv-signer the mnemonic is sealed for: the operator
	// compares it with the one printed by `dv-signer admin init`.
	IdentityFingerprint string    `json:"identity_fingerprint"`
	ExpiresAt           time.Time `json:"expires_at"`
} //	@name	OwnerMnemonicResponse
