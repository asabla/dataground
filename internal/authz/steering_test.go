package authz_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
)

func steeringRequest() authz.SteeringRequest {
	return authz.SteeringRequest{
		Target: authz.SteeringTarget{
			IsolationDomainID: testDomain, ServiceID: "svc_00000000000000000001", RevisionID: "rev_00000000000000000001",
			SessionID: "ses_00000000000000000001", TurnID: "trn_00000000000000000001",
		},
		ConnectionID: "con_00000000000000000001", CommandID: "cmd_00000000000000000001",
		CorrelationID: "cor_00000000000000000001", ClientSequence: 1,
	}
}

func TestSteeringBindsEachControllerAndPolicyPhase(t *testing.T) {
	req := steeringRequest()
	source := []byte(`permit(principal == DataGround::User::"usr_00000000000000000001",
		action == DataGround::Action::"steer", resource == DataGround::AgentSession::"ses_00000000000000000001")
		when { context.phase == "entry" && context.connectionID == "con_00000000000000000001"
		&& context.isolationDomainID == "iso_00000000000000000001" && context.turnID == "trn_00000000000000000001"
		&& context.revisionID == "rev_00000000000000000001" && context.serviceID == "svc_00000000000000000001" };
		permit(principal == DataGround::User::"usr_00000000000000000002",action,resource) when {context.phase == "effect"};`)
	policy, err := authz.NewSteeringPolicy(req.Target, "controllers", source)
	if err != nil {
		t.Fatal(err)
	}
	clear(source)
	for _, tc := range []struct {
		actor string
		phase authz.SteeringPhase
		want  authz.Outcome
	}{
		{testActor, authz.SteeringEntry, authz.OutcomeAllowed},
		{testActor, authz.SteeringEffect, authz.OutcomeDenied},
		{otherActor, authz.SteeringEntry, authz.OutcomeDenied},
		{otherActor, authz.SteeringEffect, authz.OutcomeAllowed},
	} {
		decision, err := policy.Decide(t.Context(), newPrincipal(t, tc.actor, testDomain), req, tc.phase)
		if err != nil || decision.Request() != req || decision.Phase() != tc.phase || decision.ActorID() != tc.actor ||
			decision.ActorKind() != authn.PrincipalHuman || decision.Outcome() != tc.want ||
			decision.Policy().PolicySetID != "controllers" || !strings.HasPrefix(decision.Policy().Digest, "sha256:") {
			t.Fatal("wrong controller, scope or phase", err)
		}
	}
	req.ConnectionID = "con_00000000000000000002"
	d, err := policy.Decide(t.Context(), newPrincipal(t, testActor, testDomain), req, authz.SteeringEntry)
	if err != nil || d.Outcome() != authz.OutcomeDenied {
		t.Fatal("a different connection inherited permission")
	}
}

func TestSteeringScopeAndPolicyFailure(t *testing.T) {
	req := steeringRequest()
	principal := newPrincipal(t, testActor, testDomain)
	for _, source := range []string{"", "  ", "permit("} {
		if _, err := authz.NewSteeringPolicy(req.Target, "controllers", []byte(source)); err == nil {
			t.Fatal("invalid policy accepted")
		}
	}
	policy, err := authz.NewSteeringPolicy(req.Target, "controllers", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*authz.SteeringRequest){
		func(r *authz.SteeringRequest) { r.Target.TurnID = "trn_00000000000000000002" },
		func(r *authz.SteeringRequest) { r.Target.SessionID = "ses_00000000000000000002" },
		func(r *authz.SteeringRequest) { r.Target.ServiceID = "svc_00000000000000000002" },
		func(r *authz.SteeringRequest) { r.Target.RevisionID = "rev_00000000000000000002" },
	} {
		other := req
		change(&other)
		d, err := policy.Decide(t.Context(), principal, other, authz.SteeringEntry)
		if err != nil || d.Outcome() != authz.OutcomeUnavailable || d.Policy() != (authz.PolicyDescriptor{}) {
			t.Fatal("policy crossed target boundary")
		}
	}
	foreign := newPrincipal(t, testActor, "iso_00000000000000000002")
	if _, err := policy.Decide(t.Context(), foreign, req, authz.SteeringEntry); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("foreign principal admitted")
	}
	workload, err := authn.NewPrincipal(authn.PrincipalInput{ID: testActor, Kind: authn.PrincipalSandboxWorkload, Issuer: "test", Subject: testActor, Audience: authn.APIAudience, IsolationDomains: []string{testDomain}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := policy.Decide(t.Context(), workload, req, authz.SteeringEntry)
	if err != nil || d.Outcome() != authz.OutcomeDenied {
		t.Fatal("workload became a controller")
	}
	broken, err := authz.NewSteeringPolicy(req.Target, "broken", []byte(`permit(principal,action,resource); permit(principal,action,resource) when {context.unknown};`))
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []*authz.SteeringPolicy{nil, broken} {
		d, err := candidate.Decide(t.Context(), principal, req, authz.SteeringEffect)
		if err != nil || d.Outcome() != authz.OutcomeUnavailable {
			t.Fatal("missing policy or evaluation error authorized steering")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := policy.Decide(ctx, principal, req, authz.SteeringEntry); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := policy.Decide(t.Context(), principal, req, "unknown"); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal("unknown phase accepted")
	}
	req.ClientSequence = 0
	if _, err := policy.Decide(t.Context(), principal, req, authz.SteeringEntry); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal("invalid sequence accepted")
	}
}
