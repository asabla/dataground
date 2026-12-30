package authz

import (
	"bytes"
	"context"
	"regexp"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/asabla/dataground/internal/authn"
)

const CheckpointContract = "dataground.offline-checkpoint/v1"

const WorkspaceCheckpointContract = "dataground.offline-checkpoint/v2"

const HistoryCheckpointContract = "dataground.offline-checkpoint/v3"

const HostedCheckpointContract = "dataground.offline-checkpoint/v4"
const HostRecoveryContract = "dataground.offline-host-recovery/v1"

const OwnerRecoveryContract = "dataground.offline-owner-recovery/v1"

const CheckpointPurgeContract = "dataground.offline-checkpoint-purge/v1"

type CheckpointAction string

const (
	reconcileRelocatedTurn     CheckpointAction = "reconcileRelocatedTurn"
	reconcileRecordedTurn      CheckpointAction = "reconcileRecordedTurn"
	reconcileRecoveredTurn     CheckpointAction = "reconcileRecoveredTurn"
	continueRecoveredSession   CheckpointAction = "continueRecoveredSession"
	SaveHostedCheckpoint       CheckpointAction = "saveHostedCheckpoint"
	RestoreHostedCheckpoint    CheckpointAction = "restoreHostedCheckpoint"
	RecoverHostedCheckpoint    CheckpointAction = "recoverHostedCheckpoint"
	PurgeExpiredCheckpoint     CheckpointAction = "purgeExpiredCheckpoint"
	ReplaceOfflineOwner        CheckpointAction = "replaceOfflineOwner"
	SaveHistoryCheckpoint      CheckpointAction = "saveHistoryCheckpoint"
	RestoreHistoryCheckpoint   CheckpointAction = "restoreHistoryCheckpoint"
	SaveCheckpoint             CheckpointAction = "saveCheckpoint"
	RestoreCheckpoint          CheckpointAction = "restoreCheckpoint"
	SaveWorkspaceCheckpoint    CheckpointAction = "saveWorkspaceCheckpoint"
	RestoreWorkspaceCheckpoint CheckpointAction = "restoreWorkspaceCheckpoint"
)

func (a CheckpointAction) Contract() string {
	switch a {
	case reconcileRelocatedTurn:
		return RelocatedFollowupContract
	case reconcileRecordedTurn:
		return RecordedFollowupContract
	case reconcileRecoveredTurn:
		return FollowupReconciliationContract
	case continueRecoveredSession:
		return FollowupContract
	case SaveHostedCheckpoint, RestoreHostedCheckpoint:
		return HostedCheckpointContract
	case RecoverHostedCheckpoint:
		return HostRecoveryContract
	case PurgeExpiredCheckpoint:
		return CheckpointPurgeContract
	case ReplaceOfflineOwner:
		return OwnerRecoveryContract
	case SaveHistoryCheckpoint, RestoreHistoryCheckpoint:
		return HistoryCheckpointContract
	case SaveCheckpoint, RestoreCheckpoint:
		return CheckpointContract
	case SaveWorkspaceCheckpoint, RestoreWorkspaceCheckpoint:
		return WorkspaceCheckpointContract
	}
	return ""
}

func (a CheckpointAction) allowsHost(route HostRoute, host string) bool {
	switch a {
	case SaveHostedCheckpoint:
		return host == route.Source
	case RestoreHostedCheckpoint:
		return host == route.Source || host == route.Destination
	case RecoverHostedCheckpoint, continueRecoveredSession, reconcileRecoveredTurn, reconcileRecordedTurn, reconcileRelocatedTurn:
		return host == route.Destination
	default:
		return false
	}
}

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
	contract   string
	target     CheckpointTarget
	descriptor PolicyDescriptor
	policies   *cedar.PolicySet
}

func NewCheckpointPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(CheckpointContract, target, id, source)
}

// NewWorkspaceCheckpointPolicy requires an explicit installation. A wildcard
// permit for continuation metadata must never grant access to workspace files.
func NewWorkspaceCheckpointPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(WorkspaceCheckpointContract, target, id, source)
}

// NewHistoryCheckpointPolicy authorizes v3 history on the original host.
func NewHistoryCheckpointPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(HistoryCheckpointContract, target, id, source)
}

func NewHostedCheckpointPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(HostedCheckpointContract, target, id, source)
}

func NewHostRecoveryPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(HostRecoveryContract, target, id, source)
}

// Owner replacement requires an independent grant even for the original actor.
func NewOwnerRecoveryPolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(OwnerRecoveryContract, target, id, source)
}

func NewCheckpointPurgePolicy(target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	return newCheckpointPolicy(CheckpointPurgeContract, target, id, source)
}

func newCheckpointPolicy(contract string, target CheckpointTarget, id string, source []byte) (*CheckpointPolicy, error) {
	if !target.Valid() || !policySetIDPattern.MatchString(id) || len(source) == 0 || len(source) > maximumPolicyBytes {
		return nil, ErrInvalid
	}
	frozen := bytes.Clone(source)
	policies, err := cedar.NewPolicySetFromBytes(id+".cedar", frozen)
	if err != nil {
		return nil, ErrInvalid
	}
	for range policies.All() {
		return &CheckpointPolicy{contract: contract, target: target, policies: policies, descriptor: PolicyDescriptor{PolicySetID: id, Digest: authorizationPolicyDigest([]byte(contract), frozen)}}, nil
	}
	return nil, ErrInvalid
}

type CheckpointPhase string

const (
	CheckpointEntry  CheckpointPhase = "entry"
	CheckpointEffect CheckpointPhase = "effect"
)

func (p *CheckpointPolicy) Decide(ctx context.Context, actor authn.Principal, target CheckpointTarget, action CheckpointAction, phase CheckpointPhase) (Outcome, PolicyDescriptor) {
	return p.DecideOnHost(ctx, actor, target, action, phase, HostRoute{}, "")
}

func (p *CheckpointPolicy) DecideOnHost(ctx context.Context, actor authn.Principal, target CheckpointTarget, action CheckpointAction, phase CheckpointPhase, route HostRoute, host string) (Outcome, PolicyDescriptor) {
	return p.decide(ctx, actor, target, action, phase, route, host, cedar.RecordMap{})
}

func (p *CheckpointPolicy) decide(ctx context.Context, actor authn.Principal, target CheckpointTarget, action CheckpointAction, phase CheckpointPhase, route HostRoute, host string, fields cedar.RecordMap) (Outcome, PolicyDescriptor) {
	if p == nil || p.policies == nil || p.target != target || ctx == nil || ctx.Err() != nil ||
		action.Contract() != p.contract || (phase != CheckpointEntry && phase != CheckpointEffect) {
		return OutcomeUnavailable, PolicyDescriptor{}
	}
	if !actor.Valid() || !actor.AllowsIsolationDomain(target.IsolationDomainID) || (actor.Kind() != authn.PrincipalHuman && actor.Kind() != authn.PrincipalService) {
		return OutcomeDenied, p.descriptor
	}
	kind, _ := cedarPrincipalType(actor.Kind())
	fields["isolationDomainID"] = cedar.String(target.IsolationDomainID)
	fields["sessionID"] = cedar.String(target.SessionID)
	fields["phase"] = cedar.String(phase)
	switch p.contract {
	case HostedCheckpointContract, HostRecoveryContract, FollowupContract, FollowupReconciliationContract, RecordedFollowupContract, RelocatedFollowupContract:
		if !route.Valid() || !action.allowsHost(route, host) {
			return OutcomeDenied, p.descriptor
		}
		fields["hostID"] = cedar.String(host)
		fields["sourceHostID"] = cedar.String(route.Source)
		fields["destinationHostID"] = cedar.String(route.Destination)
	}
	result, diagnostic := cedar.Authorize(p.policies, nil, cedar.Request{
		Principal: cedar.NewEntityUID(cedar.EntityType(kind), cedar.String(actor.ID())),
		Action:    cedar.NewEntityUID(actionEntityType, cedar.String(action)),
		Resource:  cedar.NewEntityUID("DataGround::SessionCheckpoint", cedar.String(target.CheckpointID)),
		Context:   cedar.NewRecord(fields),
	})
	if ctx.Err() != nil || len(diagnostic.Errors) != 0 {
		return OutcomeUnavailable, p.descriptor
	}
	if result == cedar.Allow {
		return OutcomeAllowed, p.descriptor
	}
	return OutcomeDenied, p.descriptor
}
