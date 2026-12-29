package authz

import (
	"bytes"
	"context"
	"regexp"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/asabla/dataground/internal/authn"
)

const SteeringPolicyContract = "dataground.session-steering-policy/v1"

type SteeringPhase string

const (
	SteeringEntry  SteeringPhase = "entry"
	SteeringEffect SteeringPhase = "effect"
)

var (
	steeringSessionID    = regexp.MustCompile(`^ses_[0-9a-z]{20,32}$`)
	steeringTurnID       = regexp.MustCompile(`^trn_[0-9a-z]{20,32}$`)
	steeringConnectionID = regexp.MustCompile(`^con_[0-9a-z]{20,32}$`)
	steeringCommandID    = regexp.MustCompile(`^cmd_[0-9a-z]{20,32}$`)
)

// SteeringTarget contains platform identifiers only. The session owner binds
// this scope to the active native turn before accepting controller input.
type SteeringTarget struct {
	IsolationDomainID string
	ServiceID         string
	RevisionID        string
	SessionID         string
	TurnID            string
}

func (target SteeringTarget) Valid() bool {
	return domainIDPattern.MatchString(target.IsolationDomainID) &&
		invocationAuditServiceIDPattern.MatchString(target.ServiceID) &&
		invocationAuditRevisionIDPattern.MatchString(target.RevisionID) &&
		steeringSessionID.MatchString(target.SessionID) && steeringTurnID.MatchString(target.TurnID)
}

type SteeringRequest struct {
	Target          SteeringTarget
	ConnectionID    string
	CommandID       string
	CorrelationID   string
	ClientSequence  int64
	ExpectedVersion int64
}

func (request SteeringRequest) valid() bool {
	return request.Target.Valid() && steeringConnectionID.MatchString(request.ConnectionID) &&
		steeringCommandID.MatchString(request.CommandID) && correlationIDPattern.MatchString(request.CorrelationID) &&
		request.ClientSequence > 0 && request.ExpectedVersion >= 0
}

type SteeringPolicy struct {
	target     SteeringTarget
	descriptor PolicyDescriptor
	policies   *cedar.PolicySet
}

// NewSteeringPolicy pins a policy snapshot to one platform turn. Even a
// blanket permit in this snapshot cannot be reused for a different turn.
func NewSteeringPolicy(target SteeringTarget, policySetID string, source []byte) (*SteeringPolicy, error) {
	if !target.Valid() || !policySetIDPattern.MatchString(policySetID) || len(source) == 0 || len(source) > maximumPolicyBytes {
		return nil, ErrInvalid
	}
	frozen := bytes.Clone(source)
	policies, err := cedar.NewPolicySetFromBytes(policySetID+".cedar", frozen)
	if err != nil {
		return nil, ErrInvalid
	}
	for range policies.All() {
		return &SteeringPolicy{target: target, policies: policies, descriptor: PolicyDescriptor{
			PolicySetID: policySetID, Digest: authorizationPolicyDigest([]byte(SteeringPolicyContract), frozen),
		}}, nil
	}
	return nil, ErrInvalid
}

// A decision is immutable outside this package. The journal takes the
// initiating identity from the decision, never from a command payload.
type SteeringDecision struct {
	request SteeringRequest
	actor   string
	kind    authn.PrincipalKind
	phase   SteeringPhase
	policy  PolicyDescriptor
	outcome Outcome
}

func (d SteeringDecision) Request() SteeringRequest       { return d.request }
func (d SteeringDecision) ActorID() string                { return d.actor }
func (d SteeringDecision) ActorKind() authn.PrincipalKind { return d.kind }
func (d SteeringDecision) Phase() SteeringPhase           { return d.phase }
func (d SteeringDecision) Policy() PolicyDescriptor       { return d.policy }
func (d SteeringDecision) Outcome() Outcome               { return d.outcome }

// Decide retains denied and unavailable outcomes for audit. Only an explicit
// allow on the requested phase can authorize progress.
func (policy *SteeringPolicy) Decide(ctx context.Context, principal authn.Principal, request SteeringRequest, phase SteeringPhase) (SteeringDecision, error) {
	if ctx == nil || !principal.Valid() || !request.valid() || (phase != SteeringEntry && phase != SteeringEffect) {
		return SteeringDecision{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return SteeringDecision{}, err
	}
	decision := SteeringDecision{request: request, actor: principal.ID(), kind: principal.Kind(), phase: phase, outcome: OutcomeUnavailable}
	target := request.Target
	if !principal.AllowsIsolationDomain(target.IsolationDomainID) {
		return SteeringDecision{}, ErrDenied
	}
	if policy == nil || policy.policies == nil || policy.target != target {
		return decision, nil
	}
	decision.policy = policy.descriptor
	if principal.Kind() != authn.PrincipalHuman && principal.Kind() != authn.PrincipalService {
		decision.outcome = OutcomeDenied
		return decision, nil
	}
	entityType, _ := cedarPrincipalType(principal.Kind())
	result, diagnostic := cedar.Authorize(policy.policies, nil, cedar.Request{
		Principal: cedar.NewEntityUID(cedar.EntityType(entityType), cedar.String(principal.ID())),
		Action:    cedar.NewEntityUID(actionEntityType, "steer"),
		Resource:  cedar.NewEntityUID("DataGround::AgentSession", cedar.String(target.SessionID)),
		Context: cedar.NewRecord(cedar.RecordMap{
			"isolationDomainID": cedar.String(target.IsolationDomainID),
			"serviceID":         cedar.String(target.ServiceID), "revisionID": cedar.String(target.RevisionID),
			"turnID": cedar.String(target.TurnID), "connectionID": cedar.String(request.ConnectionID),
			"phase": cedar.String(phase),
		}),
	})
	if err := ctx.Err(); err != nil {
		return SteeringDecision{}, err
	}
	if len(diagnostic.Errors) == 0 {
		decision.outcome = OutcomeDenied
		if result == cedar.Allow {
			decision.outcome = OutcomeAllowed
		}
	}
	return decision, nil
}
