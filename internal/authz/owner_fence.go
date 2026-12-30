package authz

import (
	"crypto/ed25519"
	"encoding/hex"
	"regexp"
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

const HostFenceContract = "dataground.offline-owner-fence/v2"

var checkpointHostID = regexp.MustCompile(`^hst_[0-9a-z]{20,32}$`)

// A route comes from trusted placement configuration. Source and destination
// identify distinct host incarnations, never addresses supplied by a client.
type HostRoute struct {
	Source, Destination string
	WitnessKey          [ed25519.PublicKeySize]byte
}

func (r HostRoute) Valid() bool {
	return checkpointHostID.MatchString(r.Source) && checkpointHostID.MatchString(r.Destination) && r.Source != r.Destination && r.WitnessKey != ([32]byte{})
}

// The v2 witness attests source exclusion for this one destination. Embedding
// the canonical v1 fields preserves their scope without accepting a v1 signature.
func (f OwnerFence) HostSigningBytes(route HostRoute) ([]byte, error) {
	original, err := f.SigningBytes()
	if err != nil || !route.Valid() {
		return nil, ErrInvalid
	}
	return []byte(strings.Join([]string{HostFenceContract, route.Source, route.Destination, hex.EncodeToString(route.WitnessKey[:]), string(original)}, "\n")), nil
}

func (f OwnerFence) VerifiedForHost(route HostRoute, signature []byte) bool {
	msg, err := f.HostSigningBytes(route)
	return err == nil && ed25519.Verify(route.WitnessKey[:], msg, signature)
}

const FollowupFenceContract = "dataground.offline-followup-fence/v1"

// FollowupSigningBytes attests exclusion of the attached destination launch,
// never a terminal result. The witness signs only after confirming its loss.
// Embed the original route and require a third, distinct host incarnation.
func (f OwnerFence) FollowupSigningBytes(t FollowupTarget, original HostRoute, replacement string) ([]byte, error) {
	launch, err := f.HostSigningBytes(original)
	if err != nil || !t.Valid() || t.CheckpointTarget != f.Target || !checkpointHostID.MatchString(replacement) || replacement == original.Source || replacement == original.Destination {
		return nil, ErrInvalid
	}
	return []byte(strings.Join([]string{FollowupFenceContract, replacement, t.TurnID, hex.EncodeToString(t.PromptDigest[:]), string(launch)}, "\n")), nil
}

func (f OwnerFence) VerifiedForFollowup(t FollowupTarget, original HostRoute, replacement string, signature []byte) bool {
	msg, err := f.FollowupSigningBytes(t, original, replacement)
	return err == nil && ed25519.Verify(original.WitnessKey[:], msg, signature)
}
