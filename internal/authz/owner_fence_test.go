package authz_test

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
)

func TestOfflineOwnerFenceSignatureScope(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	target := authz.CheckpointTarget{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")}
	f := authz.OwnerFence{Target: target, AttemptID: identity.New("cor"), Binding: [32]byte{0xab}}
	msg, err := f.SigningBytes()
	want := "dataground.offline-owner-fence/v1\n" + target.IsolationDomainID + "\n" + target.SessionID + "\n" + target.CheckpointID + "\n" + f.AttemptID + "\nab" + strings.Repeat("00", 31)
	if err != nil || string(msg) != want {
		t.Fatal("unexpected witness format", err)
	}
	sig := ed25519.Sign(private, msg)
	pin := [32]byte(pub)
	if !f.VerifiedBy(pin, sig) || f.VerifiedBy([32]byte{}, sig) || f.VerifiedBy(pin, sig[:63]) {
		t.Fatal("invalid witness verification")
	}
	for _, change := range []func(*authz.OwnerFence){
		func(f *authz.OwnerFence) { f.Target.IsolationDomainID = identity.New("iso") },
		func(f *authz.OwnerFence) { f.Target.SessionID = identity.New("ses") },
		func(f *authz.OwnerFence) { f.Target.CheckpointID = identity.New("cpt") },
		func(f *authz.OwnerFence) { f.AttemptID = identity.New("cor") },
		func(f *authz.OwnerFence) { f.Binding[31]++ },
	} {
		altered := f
		change(&altered)
		if altered.VerifiedBy(pin, sig) {
			t.Fatal("accepted altered witness statement")
		}
	}
	invalid := f
	invalid.AttemptID += "\n"
	if _, err := invalid.SigningBytes(); err == nil {
		t.Fatal("ambiguous identifier accepted")
	}
	f.Binding = [32]byte{}
	if _, err := f.SigningBytes(); err == nil {
		t.Fatal("missing binding accepted")
	}
}

func TestOfflineFollowupFenceScope(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	checkpoint := authz.CheckpointTarget{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")}
	target, err := authz.NewFollowupTarget(checkpoint, identity.New("trn"), "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	route := authz.HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: [32]byte(pub)}
	replacement := identity.New("hst")
	fence := authz.OwnerFence{Target: checkpoint, AttemptID: identity.New("cor"), Binding: [32]byte{1}}
	for _, invalid := range []string{"", route.Source, route.Destination, replacement + "\n"} {
		if _, err := fence.FollowupSigningBytes(target, route, invalid); err == nil {
			t.Fatal("invalid successor")
		}
	}
	msg, err := fence.FollowupSigningBytes(target, route, replacement)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(private, msg)
	host, err := fence.HostSigningBytes(route)
	if err != nil {
		t.Fatal(err)
	}
	if !fence.VerifiedForFollowup(target, route, replacement, sig) || fence.VerifiedForHost(route, sig) || fence.VerifiedForFollowup(target, route, replacement, ed25519.Sign(private, host)) {
		t.Fatal("confused fence contracts")
	}
	altered := target
	altered.PromptDigest[0] ^= 1
	if fence.VerifiedForFollowup(altered, route, replacement, sig) || fence.VerifiedForFollowup(target, route, identity.New("hst"), sig) {
		t.Fatal("accepted substituted input or destination")
	}
}
