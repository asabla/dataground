package authz

import (
	"bytes"
	"context"
	"regexp"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/asabla/dataground/internal/authn"
)

const CheckpointContract = "dataground.offline-checkpoint/v1"

type CheckpointAction string

const (
	SaveCheckpoint    CheckpointAction = "saveCheckpoint"
	RestoreCheckpoint CheckpointAction = "restoreCheckpoint"
)

var checkpointIDPattern = regexp.MustCompile(`^cpt_[0-9a-z]{20,32}$`)

type CheckpointTarget struct {
	IsolationDomainID string
	SessionID         string
	CheckpointID      string
}

func (t CheckpointTarget) Valid() bool {
	return domainIDPattern.MatchString(t.IsolationDomainID) && steeringSessionID.MatchString(t.SessionID) && checkpointIDPattern.MatchString(t.CheckpointID)
}

// Checkpoint policies are independent of steering grants and scoped to one
// immutable object. Even a wildcard permit cannot move across checkpoints.
type CheckpointPolicy struct {
	target     CheckpointTarget
	descriptor PolicyDescriptor
	policies   *cedar.PolicySet
}

func NewCheckpointPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	if !target.Valid() || !policySetIDPattern.MatchString(id) || len(source) == 0 || len(source) > maximumPolicyBytes {
		return nil, ErrInvalid
	}
	frozen := bytes.Clone(source)
	policies, err := cedar.NewPolicySetFromBytes(id+".cedar", frozen)
	if err != nil {
		return nil, ErrInvalid
	}
	for range policies.All() {
		return &CheckpointPolicy{target: target, policies: policies, descriptor: PolicyDescriptor{PolicySetID: id, Digest: authorizationPolicyDigest([]byte(CheckpointContract), frozen)}}, nil
	}
	return nil, ErrInvalid
}

type CheckpointPhase string

const (
	CheckpointEntry  CheckpointPhase = "entry"
	CheckpointEffect CheckpointPhase = "effect"
)

func (p *CheckpointPolicy) Decide(ctx context.Context, actor authn.Principal, target CheckpointTarget, action CheckpointAction, phase CheckpointPhase) (Outcome, PolicyDescriptor) {
	if p == nil || p.policies == nil || p.target != target || ctx == nil || ctx.Err() != nil ||
		(action != SaveCheckpoint && action != RestoreCheckpoint) || (phase != CheckpointEntry && phase != CheckpointEffect) {
		return OutcomeUnavailable, PolicyDescriptor{}
	}
	if !actor.Valid() || !actor.AllowsIsolationDomain(target.IsolationDomainID) || (actor.Kind() != authn.PrincipalHuman && actor.Kind() != authn.PrincipalService) {
		return OutcomeDenied, p.descriptor
	}
	kind, _ := cedarPrincipalType(actor.Kind())
	result, diagnostic := cedar.Authorize(p.policies, nil, cedar.Request{
		Principal: cedar.NewEntityUID(cedar.EntityType(kind), cedar.String(actor.ID())),
		Action:    cedar.NewEntityUID(actionEntityType, cedar.String(action)),
		Resource:  cedar.NewEntityUID("DataGround::SessionCheckpoint", cedar.String(target.CheckpointID)),
		Context: cedar.NewRecord(cedar.RecordMap{
			"isolationDomainID": cedar.String(target.IsolationDomainID),
			"sessionID":         cedar.String(target.SessionID), "phase": cedar.String(phase),
		}),
	})
	if ctx.Err() != nil || len(diagnostic.Errors) != 0 {
		return OutcomeUnavailable, p.descriptor
	}
	if result == cedar.Allow {
		return OutcomeAllowed, p.descriptor
	}
	return OutcomeDenied, p.descriptor
}
