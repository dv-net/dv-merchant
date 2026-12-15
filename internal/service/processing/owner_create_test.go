package processing

import (
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"github.com/dv-net/go-bip39"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	signerv1 "github.com/dv-net/dv-signer/api/signer/v1"
	"github.com/dv-net/dv-signer/pkg/importseal"

	ownerv1 "github.com/dv-net/dv-processing/api/processing/owner/v1"
)

func TestMasterFingerprint(t *testing.T) {
	// BIP32 test vector 1
	seed, err := hex.DecodeString("000102030405060708090a0b0c0d0e0f")
	require.NoError(t, err)
	fp, err := masterFingerprint(seed)
	require.NoError(t, err)
	require.Equal(t, "3442193e", fp)
}

func TestSealMnemonic(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	ownerID := uuid.NewString()
	prep := &ownerv1.PrepareCreateResponse{OwnerId: ownerID, ImportKeyId: "ik1", ImportPublicKey: priv.PublicKey().Bytes()}

	entropy, err := bip39.NewEntropy(256)
	require.NoError(t, err)
	mnemonic, err := bip39.NewMnemonic(entropy)
	require.NoError(t, err)

	sealed, fp, err := sealMnemonic(prep, mnemonic)
	require.NoError(t, err)
	want, err := masterFingerprint(bip39.NewSeed(mnemonic, ""))
	require.NoError(t, err)
	require.Equal(t, want, fp)
	require.Equal(t, "ik1", sealed.GetImportKeyId())

	hk, err := hpke.NewDHKEMPrivateKey(priv)
	require.NoError(t, err)
	open := func(owner string) ([]byte, error) {
		r, err := hpke.NewRecipient(sealed.GetEncapsulatedKey(), hk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), importseal.Info())
		require.NoError(t, err)
		return r.Open(importseal.AAD("ik1", owner), sealed.GetSealedBlob())
	}

	plain, err := open(ownerID)
	require.NoError(t, err)
	var payload signerv1.ImportPayload
	require.NoError(t, proto.Unmarshal(plain, &payload))
	require.Equal(t, mnemonic, string(payload.GetMnemonic()))
	require.Empty(t, payload.GetPassphrase())

	_, err = open(uuid.NewString())
	require.Error(t, err, "the blob opens only for the reserved owner")
}

func TestOwnerDrafts(t *testing.T) {
	newDraft := func() *ownerDraft {
		return &ownerDraft{
			ownerID:   uuid.New(),
			check:     map[int][]byte{2: []byte("abandon"), 7: []byte("zoo"), 20: []byte("about")},
			expiresAt: time.Now().Add(time.Minute),
		}
	}
	user := uuid.New()
	right := map[int]string{2: "abandon", 7: " ZOO ", 20: "about"}

	t.Run("right words", func(t *testing.T) {
		var d ownerDrafts
		draft := newDraft()
		d.put(user, draft)
		got, err := d.check(user, right)
		require.NoError(t, err)
		require.Same(t, draft, got)
	})

	t.Run("a wrong or missing word", func(t *testing.T) {
		var d ownerDrafts
		d.put(user, newDraft())
		_, err := d.check(user, map[int]string{2: "abandon", 7: "zoo", 20: "ability"})
		require.ErrorIs(t, err, ErrOwnerCheckWords)
		_, err = d.check(user, map[int]string{2: "abandon", 7: "zoo"})
		require.ErrorIs(t, err, ErrOwnerCheckWords)
		_, err = d.check(user, map[int]string{2: "abandon", 7: "zoo", 20: "about", 1: "x"})
		require.ErrorIs(t, err, ErrOwnerCheckWords)
		_, err = d.check(user, right)
		require.NoError(t, err, "a few attempts are allowed")
	})

	t.Run("too many attempts drop the draft", func(t *testing.T) {
		var d ownerDrafts
		d.put(user, newDraft())
		for range ownerCheckAttempts {
			_, err := d.check(user, map[int]string{2: "x", 7: "x", 20: "x"})
			require.ErrorIs(t, err, ErrOwnerCheckWords)
		}
		_, err := d.check(user, right)
		require.ErrorIs(t, err, ErrOwnerDraftNotFound)
	})

	t.Run("expired, another user, replaced", func(t *testing.T) {
		var d ownerDrafts
		old := newDraft()
		old.expiresAt = time.Now().Add(-time.Second)
		d.put(user, old)
		_, err := d.check(user, right)
		require.ErrorIs(t, err, ErrOwnerDraftNotFound)

		d.put(user, newDraft())
		_, err = d.check(uuid.New(), right)
		require.ErrorIs(t, err, ErrOwnerDraftNotFound)

		replaced := newDraft()
		d.put(user, newDraft())
		d.put(user, replaced)
		got, err := d.check(user, right)
		require.NoError(t, err)
		require.Same(t, replaced, got)
	})
}

func TestCheckPositions(t *testing.T) {
	for range 100 {
		p, err := checkPositions(24)
		require.NoError(t, err)
		require.Len(t, p, ownerCheckWords)
		for i, v := range p {
			require.True(t, v >= 1 && v <= 24)
			if i > 0 {
				require.Less(t, p[i-1], v)
			}
		}
	}
}
