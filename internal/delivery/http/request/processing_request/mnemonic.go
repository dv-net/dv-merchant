package processing_request

// MnemonicRequest registers the root user in processing: either CheckWords, the words at
// the check positions of the mnemonic generated for the user (POST /processing/owner-mnemonic),
// or Mnemonic, a mnemonic the user brought.
type MnemonicRequest struct {
	Mnemonic   string      `json:"mnemonic" validate:"required_without=CheckWords"`
	CheckWords []CheckWord `json:"check_words" validate:"required_without=Mnemonic,omitempty,max=24,dive"`
} //	@name	MnemonicRequest

// CheckWord is a word of the generated mnemonic at its position (1-based).
type CheckWord struct {
	Position int    `json:"position" validate:"required,min=1,max=24"`
	Word     string `json:"word" validate:"required,max=16"`
} //	@name	CheckWord
