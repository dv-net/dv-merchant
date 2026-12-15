package processing

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/btcutil/hdkeychain"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/dv-net/go-bip39"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	signerv1 "github.com/dv-net/dv-signer/api/signer/v1"
	"github.com/dv-net/dv-signer/pkg/attest"
	"github.com/dv-net/dv-signer/pkg/importseal"

	ownerv1 "github.com/dv-net/dv-processing/api/processing/owner/v1"

	"github.com/dv-net/dv-merchant/internal/service/setting"
)

// The mnemonic of a new owner is generated here and sealed at once for dv-signer
// (dv-signer pkg/importseal) with the owner id reserved by processing
// (OwnerService.PrepareCreate): processing and the network to it see only the sealed
// blob. The words go to the root user once, to be written down; only the blob, the
// master fingerprint and the words to check are kept, in memory, until the user
// confirms (RegisterGeneratedOwner) or the draft expires.

const (
	ownerMnemonicEntropyBits = 256
	ownerDraftTTL            = 15 * time.Minute
	ownerCheckWords          = 3
	ownerCheckAttempts       = 5
)

var (
	ErrOwnerDraftNotFound = errors.New("the mnemonic was not generated or has expired: generate a new one")
	ErrOwnerCheckWords    = errors.New("the words do not match the mnemonic")
	// ErrSignerIdentityChanged: processing gave another dv-signer identity key than the one
	// pinned at the first owner creation (setting signer_identity_public_key).
	ErrSignerIdentityChanged = errors.New("the dv-signer identity key differs from the pinned one: " +
		"if dv-signer was re-initialized on purpose, an administrator replaces signer_identity_public_key in the settings")
	ErrSignerFingerprint = errors.New("dv-signer stored another mnemonic than the one generated (master fingerprint differs)")
)

// OwnerMnemonic is a generated mnemonic shown to the root user once.
type OwnerMnemonic struct {
	Words []string
	// CheckPositions (1-based) are the words the user types back to confirm.
	CheckPositions []int
	// IdentityFingerprint of the dv-signer the mnemonic is sealed for, to compare with
	// the one printed by `dv-signer admin init`.
	IdentityFingerprint string
	ExpiresAt           time.Time
}

type ownerDraft struct {
	ownerID     uuid.UUID
	externalID  string
	sealed      *ownerv1.SealedMnemonic
	fingerprint string
	check       map[int][]byte
	attempts    int
	expiresAt   time.Time
}

func (d *ownerDraft) wipe() {
	for _, w := range d.check {
		clear(w)
	}
}

// ownerDrafts keeps one draft per user, in memory only.
type ownerDrafts struct {
	mu sync.Mutex
	m  map[uuid.UUID]*ownerDraft
}

func (d *ownerDrafts) put(userID uuid.UUID, draft *ownerDraft) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.m == nil {
		d.m = make(map[uuid.UUID]*ownerDraft)
	}
	now := time.Now()
	for id, old := range d.m {
		if id == userID || !now.Before(old.expiresAt) {
			old.wipe()
			delete(d.m, id)
		}
	}
	d.m[userID] = draft
}

func (d *ownerDrafts) drop(userID uuid.UUID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if old, ok := d.m[userID]; ok {
		old.wipe()
		delete(d.m, userID)
	}
}

// check compares the words with the draft of the user and returns the draft. Too many
// wrong attempts drop it.
func (d *ownerDrafts) check(userID uuid.UUID, words map[int]string) (*ownerDraft, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	draft, ok := d.m[userID]
	if !ok || !time.Now().Before(draft.expiresAt) {
		if ok {
			draft.wipe()
			delete(d.m, userID)
		}
		return nil, ErrOwnerDraftNotFound
	}
	match := len(words) == len(draft.check)
	for pos, want := range draft.check {
		got := []byte(strings.ToLower(strings.TrimSpace(words[pos])))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			match = false
		}
	}
	if !match {
		draft.attempts++
		if draft.attempts >= ownerCheckAttempts {
			draft.wipe()
			delete(d.m, userID)
			return nil, fmt.Errorf("%w; too many attempts, generate a new mnemonic", ErrOwnerCheckWords)
		}
		return nil, ErrOwnerCheckWords
	}
	return draft, nil
}

// GenerateOwnerMnemonic generates the mnemonic of the root user's owner, seals it for
// dv-signer and keeps the draft until RegisterGeneratedOwner. A new call replaces the
// draft of the user.
func (s *Service) GenerateOwnerMnemonic(ctx context.Context, userID uuid.UUID, externalID string) (*OwnerMnemonic, error) {
	prep, identity, err := s.prepareOwner(ctx, externalID)
	if err != nil {
		return nil, err
	}

	entropy, err := bip39.NewEntropy(ownerMnemonicEntropyBits)
	if err != nil {
		return nil, fmt.Errorf("generate entropy: %w", err)
	}
	mnemonic, err := bip39.NewMnemonic(entropy)
	clear(entropy)
	if err != nil {
		return nil, fmt.Errorf("generate mnemonic: %w", err)
	}

	sealed, fingerprint, err := sealMnemonic(prep, mnemonic)
	if err != nil {
		return nil, err
	}

	words := strings.Fields(mnemonic)
	positions, err := checkPositions(len(words))
	if err != nil {
		return nil, err
	}
	check := make(map[int][]byte, len(positions))
	for _, p := range positions {
		check[p] = []byte(words[p-1])
	}

	expiresAt := time.Now().Add(ownerDraftTTL)
	if r := prep.GetExpiresAt().AsTime(); r.Before(expiresAt) {
		expiresAt = r
	}
	s.drafts.put(userID, &ownerDraft{
		ownerID:     uuid.MustParse(prep.GetOwnerId()),
		externalID:  externalID,
		sealed:      sealed,
		fingerprint: fingerprint,
		check:       check,
		expiresAt:   expiresAt,
	})

	return &OwnerMnemonic{
		Words:               words,
		CheckPositions:      positions,
		IdentityFingerprint: attest.Fingerprint(identity),
		ExpiresAt:           expiresAt,
	}, nil
}

// RegisterGeneratedOwner creates the owner of the mnemonic generated for the user, once
// the user typed back the words at the check positions (1-based).
func (s *Service) RegisterGeneratedOwner(ctx context.Context, userID uuid.UUID, words map[int]string) (*RegisterOwnerInfo, error) {
	draft, err := s.drafts.check(userID, words)
	if err != nil {
		return nil, err
	}
	info, err := s.createSealedOwner(ctx, draft.ownerID, draft.externalID, draft.sealed, draft.fingerprint)
	if err != nil {
		return nil, err
	}
	s.drafts.drop(userID)
	return info, nil
}

// CreateOwner creates an owner from a mnemonic the user brought: it is sealed here for
// dv-signer, processing gets only the sealed blob.
func (s *Service) CreateOwner(ctx context.Context, externalID string, mnemonic string) (*RegisterOwnerInfo, error) {
	mnemonic = strings.Join(strings.Fields(strings.ToLower(mnemonic)), " ")
	if !bip39.IsMnemonicValid(mnemonic) {
		return nil, errors.New("invalid mnemonic")
	}
	prep, _, err := s.prepareOwner(ctx, externalID)
	if err != nil {
		return nil, err
	}
	sealed, fingerprint, err := sealMnemonic(prep, mnemonic)
	if err != nil {
		return nil, err
	}
	return s.createSealedOwner(ctx, uuid.MustParse(prep.GetOwnerId()), externalID, sealed, fingerprint)
}

// prepareOwner reserves an owner id in processing and checks the import key with the
// pinned dv-signer identity key.
func (s *Service) prepareOwner(ctx context.Context, externalID string) (*ownerv1.PrepareCreateResponse, ed25519.PublicKey, error) {
	if !s.Initialized() {
		return nil, nil, ErrServiceNotInitialized
	}
	settings, err := s.ProcessingSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.processingService.Owner().PrepareCreate(ctx, connect.NewRequest(&ownerv1.PrepareCreateRequest{
		ClientId:   settings.ProcessingClientID,
		ExternalId: externalID,
	}))
	if err != nil {
		return nil, nil, fmt.Errorf("prepare owner in processing: %w", err)
	}
	prep := resp.Msg
	if _, err := uuid.Parse(prep.GetOwnerId()); err != nil {
		return nil, nil, fmt.Errorf("prepare owner in processing: owner id: %w", err)
	}

	identity, err := s.pinnedSignerIdentity(ctx, prep.GetIdentityPublicKey())
	if err != nil {
		return nil, nil, err
	}
	if len(prep.GetImportPublicKey()) != 32 || prep.GetImportKeyExpiresAt() == nil {
		return nil, nil, errors.New("prepare owner in processing: malformed import key")
	}
	content := attest.ImportKey{ID: prep.GetImportKeyId(), ExpiresAt: prep.GetImportKeyExpiresAt().AsTime().Unix()}
	copy(content.PublicKey[:], prep.GetImportPublicKey())
	msg, err := content.Message()
	if err != nil {
		return nil, nil, fmt.Errorf("import key: %w", err)
	}
	if err := attest.Verify(identity, msg, prep.GetImportKeySignature()); err != nil {
		return nil, nil, errors.New("the import key is not signed by the pinned dv-signer identity key")
	}
	if !time.Now().Before(prep.GetImportKeyExpiresAt().AsTime()) {
		return nil, nil, errors.New("the import key of dv-signer has expired")
	}
	return prep, identity, nil
}

// pinnedSignerIdentity returns the pinned dv-signer identity key; the first one processing
// gives is pinned (setting signer_identity_public_key, immutable).
func (s *Service) pinnedSignerIdentity(ctx context.Context, given []byte) (ed25519.PublicKey, error) {
	if len(given) != ed25519.PublicKeySize {
		return nil, errors.New("processing gave no dv-signer identity key: is processing connected to dv-signer?")
	}
	pinned, err := s.settingService.GetRootSetting(ctx, setting.SignerIdentityPublicKey)
	switch {
	case err == nil:
		key, err := hex.DecodeString(pinned.Value)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("setting %s is not a hex Ed25519 public key", setting.SignerIdentityPublicKey)
		}
		if !bytes.Equal(key, given) {
			return nil, ErrSignerIdentityChanged
		}
		return key, nil
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := s.settingService.SetRootSetting(ctx, setting.SignerIdentityPublicKey, hex.EncodeToString(given)); err != nil {
			return nil, fmt.Errorf("pin the dv-signer identity key: %w", err)
		}
		s.log.Warnw("dv-signer identity key pinned: compare its fingerprint with the one `dv-signer admin init` printed",
			"identity_fingerprint", attest.Fingerprint(given))
		return ed25519.PublicKey(slices.Clone(given)), nil
	default:
		return nil, fmt.Errorf("read the pinned dv-signer identity key: %w", err)
	}
}

// createSealedOwner creates the owner in processing and checks that dv-signer stored the
// mnemonic with the expected master fingerprint.
func (s *Service) createSealedOwner(ctx context.Context, ownerID uuid.UUID, externalID string, sealed *ownerv1.SealedMnemonic, fingerprint string) (*RegisterOwnerInfo, error) {
	settings, err := s.ProcessingSettings(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := s.processingService.Owner().Create(ctx, connect.NewRequest(&ownerv1.CreateRequest{
		ClientId:       settings.ProcessingClientID,
		ExternalId:     externalID,
		OwnerId:        ownerID.String(),
		SealedMnemonic: sealed,
	}))
	if err != nil {
		return nil, fmt.Errorf("create owner in processing: %w", err)
	}
	if resp.Msg.GetId() != ownerID.String() {
		return nil, fmt.Errorf("create owner in processing: owner id %q, reserved %s", resp.Msg.GetId(), ownerID)
	}
	if resp.Msg.GetMasterFingerprint() != fingerprint {
		s.log.Errorw("dv-signer stored another mnemonic than the one generated: the owner is not linked",
			"owner_id", ownerID, "expected_fingerprint", fingerprint, "signer_fingerprint", resp.Msg.GetMasterFingerprint())
		return nil, ErrSignerFingerprint
	}
	return &RegisterOwnerInfo{OwnerID: ownerID}, nil
}

// sealMnemonic seals the mnemonic (no passphrase) for dv-signer with the reserved owner id
// and returns it with the master fingerprint of the mnemonic.
func sealMnemonic(prep *ownerv1.PrepareCreateResponse, mnemonic string) (*ownerv1.SealedMnemonic, string, error) {
	seed := bip39.NewSeed(mnemonic, "")
	defer clear(seed)
	fingerprint, err := masterFingerprint(seed)
	if err != nil {
		return nil, "", err
	}

	payload, err := proto.Marshal(&signerv1.ImportPayload{Mnemonic: []byte(mnemonic)})
	if err != nil {
		return nil, "", fmt.Errorf("seal mnemonic: %w", err)
	}
	defer clear(payload)
	enc, blob, err := importseal.Seal(prep.GetImportPublicKey(), prep.GetImportKeyId(), prep.GetOwnerId(), payload)
	if err != nil {
		return nil, "", fmt.Errorf("seal mnemonic: %w", err)
	}
	return &ownerv1.SealedMnemonic{ImportKeyId: prep.GetImportKeyId(), EncapsulatedKey: enc, SealedBlob: blob}, fingerprint, nil
}

// masterFingerprint is the BIP32 master key fingerprint (hex of the first 4 bytes of
// hash160 of the master public key), as dv-signer reports it.
func masterFingerprint(seed []byte) (string, error) {
	master, err := hdkeychain.NewMaster(seed, &chaincfg.MainNetParams)
	if err != nil {
		return "", fmt.Errorf("master key: %w", err)
	}
	defer master.Zero()
	pub, err := master.ECPubKey()
	if err != nil {
		return "", fmt.Errorf("master public key: %w", err)
	}
	return hex.EncodeToString(btcutil.Hash160(pub.SerializeCompressed())[:4]), nil
}

// checkPositions picks distinct random word positions (1-based, ascending) to confirm.
func checkPositions(words int) ([]int, error) {
	positions := make([]int, 0, ownerCheckWords)
	for len(positions) < ownerCheckWords {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(words)))
		if err != nil {
			return nil, fmt.Errorf("pick words to check: %w", err)
		}
		p := int(n.Int64()) + 1
		if !slices.Contains(positions, p) {
			positions = append(positions, p)
		}
	}
	slices.Sort(positions)
	return positions, nil
}
