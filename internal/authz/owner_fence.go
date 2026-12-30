package authz

import (
	"crypto/ed25519"
	"encoding/hex"
	"strings"
)

const OwnerFenceContract = "dataground.offline-owner-fence/v1"

// OwnerFence identifies an irrevocably stopped launch. Only the independent
// witness may sign, after excluding further starts and confirming process exit.
type OwnerFence struct {
	Target    CheckpointTarget
	AttemptID string
	Binding   [32]byte
}

// SigningBytes has six newline-delimited ASCII fields with no trailing newline.
// The identifier grammars exclude delimiters. Binding covers the pinned runtime
// and workspace as well as the session.
func (f OwnerFence) SigningBytes() ([]byte, error) {
	if !f.Target.Valid() || !correlationIDPattern.MatchString(f.AttemptID) || f.Binding == ([32]byte{}) {
		return nil, ErrInvalid
	}
	return []byte(strings.Join([]string{OwnerFenceContract, f.Target.IsolationDomainID, f.Target.SessionID, f.Target.CheckpointID, f.AttemptID, hex.EncodeToString(f.Binding[:])}, "\n")), nil
}

func (f OwnerFence) VerifiedBy(pin [ed25519.PublicKeySize]byte, signature []byte) bool {
	msg, err := f.SigningBytes()
	return err == nil && pin != ([ed25519.PublicKeySize]byte{}) && ed25519.Verify(pin[:], msg, signature)
}
