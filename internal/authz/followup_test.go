package authz

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/identity"
)

func TestFollowupRequiresExactReviewedInputAndDestination(t *testing.T) {
	t.Parallel()
	c := CheckpointTarget{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")}
	id := identity.New("trn")
	for _, prompt := range []string{"", " \n", "a\x00b", "\xff", strings.Repeat("x", 256<<10+1)} {
		if _, err := NewFollowupTarget(c, id, prompt); !errors.Is(err, ErrInvalid) {
			t.Fatal("accepted invalid synthetic input")
		}
	}
	target, err := NewFollowupTarget(c, id, "reviewed")
	if err != nil {
		t.Fatal(err)
	}
	actor, err := authn.NewPrincipal(authn.PrincipalInput{ID: "synthetic_owner", Kind: authn.PrincipalHuman, Issuer: "test", Subject: "owner", Audience: authn.APIAudience, IsolationDomains: []string{c.IsolationDomainID}})
	if err != nil {
		t.Fatal(err)
	}
	route := HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: [32]byte{1}}
	policy, err := NewFollowupPolicy(target, "fixture", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	reconcile, err := NewFollowupReconciliationPolicy(target, "fixture", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := NewRecordedFollowupPolicy(target, "fixture", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	relocated, err := NewRelocatedFollowupPolicy(target, route, "placement", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []*FollowupPolicy{nil, policy, reconcile, recorded} {
		if got, _ := other.DecideRelocatedReconciliation(t.Context(), actor, target, CheckpointEntry, route, route.Destination); got != OutcomeUnavailable {
			t.Fatal("unrelated grant authorized relocation")
		}
	}
	if got, _ := relocated.DecideRelocatedReconciliation(t.Context(), actor, target, CheckpointEntry, route, route.Source); got != OutcomeDenied {
		t.Fatal("released on lost host")
	}
	changedRoute := route
	changedRoute.Destination = identity.New("hst")
	if got, _ := relocated.DecideRelocatedReconciliation(t.Context(), actor, target, CheckpointEffect, changedRoute, changedRoute.Destination); got != OutcomeUnavailable {
		t.Fatal("changed authorized placement")
	}
	for _, other := range []*FollowupPolicy{nil, policy, reconcile, relocated} {
		if got, _ := other.DecideRecordedReconciliation(t.Context(), actor, target, CheckpointEffect, route, route.Destination); got != OutcomeUnavailable {
			t.Fatal("unrelated grant authorized a recorded result")
		}
	}
	if got, _ := recorded.DecideReconciliation(t.Context(), actor, target, CheckpointEffect, route, route.Destination); got != OutcomeUnavailable {
		t.Fatal("recorded grant authorized workspace reconciliation")
	}
	if got, _ := recorded.Decide(t.Context(), actor, target, CheckpointEffect, route, route.Destination); got != OutcomeUnavailable {
		t.Fatal("recorded grant authorized input")
	}
	if got, _ := recorded.DecideRecordedReconciliation(t.Context(), actor, target, CheckpointEntry, route, route.Source); got != OutcomeDenied {
		t.Fatal("recorded result on source")
	}
	changed := target
	changed.PromptDigest[0] ^= 1
	if got, _ := recorded.DecideRecordedReconciliation(t.Context(), actor, changed, CheckpointEffect, route, route.Destination); got != OutcomeUnavailable {
		t.Fatal("substituted recorded prompt")
	}
	if got, _ := policy.DecideReconciliation(t.Context(), actor, target, CheckpointEffect, route, route.Destination); got != OutcomeUnavailable {
		t.Fatal("input policy transferred a turn")
	}
	if got, _ := reconcile.Decide(t.Context(), actor, target, CheckpointEffect, route, route.Destination); got != OutcomeUnavailable {
		t.Fatal("reconciliation authorized input")
	}
	if got, _ := reconcile.DecideReconciliation(t.Context(), actor, target, CheckpointEffect, route, route.Source); got != OutcomeDenied {
		t.Fatal("transfer on source")
	}
	check := func(ctx context.Context, input FollowupTarget, host string, want Outcome) {
		t.Helper()
		got, _ := policy.Decide(ctx, actor, input, CheckpointEffect, route, host)
		if got != want {
			t.Fatalf("decision %s, want %s", got, want)
		}
	}
	check(t.Context(), target, route.Destination, OutcomeAllowed)
	check(t.Context(), target, route.Source, OutcomeDenied)
	other := target
	other.TurnID = identity.New("trn")
	check(t.Context(), other, route.Destination, OutcomeUnavailable)
	other = target
	other.CheckpointID = identity.New("cpt")
	check(t.Context(), other, route.Destination, OutcomeUnavailable)
	other, err = NewFollowupTarget(c, id, "reviewed ")
	if err != nil {
		t.Fatal(err)
	}
	check(t.Context(), other, route.Destination, OutcomeUnavailable)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	check(cancelled, target, route.Destination, OutcomeUnavailable)
}
