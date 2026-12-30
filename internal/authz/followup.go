package authz

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/asabla/dataground/internal/authn"
)

const FollowupContract = "dataground.offline-followup/v1"

// FollowupTarget is an operator-reviewed input. Reusing an otherwise valid
// checkpoint or turn ID cannot authorize a different prompt.
type FollowupTarget struct {
	CheckpointTarget
	TurnID       string
	PromptDigest [32]byte
}

func NewFollowupTarget(checkpoint CheckpointTarget, turnID, prompt string) (FollowupTarget, error) {
	if len(prompt) > 256<<10 || !utf8.ValidString(prompt) || strings.TrimSpace(prompt) == "" || strings.ContainsRune(prompt, 0) {
		return FollowupTarget{}, ErrInvalid
	}
	target := FollowupTarget{CheckpointTarget: checkpoint, TurnID: turnID, PromptDigest: sha256.Sum256([]byte(prompt))}
	if !target.Valid() {
		return FollowupTarget{}, ErrInvalid
	}
	return target, nil
}

func (t FollowupTarget) Valid() bool {
	return t.CheckpointTarget.Valid() && steeringTurnID.MatchString(t.TurnID) && t.PromptDigest != ([32]byte{})
}

// A separate type keeps wildcard restore or replacement grants out of turn
// authorization. The policy resolver must pin its target independently.
type FollowupPolicy struct {
	target FollowupTarget
	policy *CheckpointPolicy
}

func NewFollowupPolicy(target FollowupTarget, id string, source []byte) (*FollowupPolicy, error) {
	if !target.Valid() {
		return nil, ErrInvalid
	}
	policy, err := newCheckpointPolicy(FollowupContract, target.CheckpointTarget, id, source)
	if err != nil {
		return nil, err
	}
	return &FollowupPolicy{target: target, policy: policy}, nil
}

func (p *FollowupPolicy) Decide(ctx context.Context, actor authn.Principal, t FollowupTarget, phase CheckpointPhase, route HostRoute, host string) (Outcome, PolicyDescriptor) {
	if p == nil || p.policy == nil || t != p.target || !t.Valid() {
		return OutcomeUnavailable, PolicyDescriptor{}
	}
	return p.policy.decide(ctx, actor, t.CheckpointTarget, continueRecoveredSession, phase, route, host, cedar.RecordMap{
		"turnID": cedar.String(t.TurnID), "promptDigest": cedar.String("sha256:" + hex.EncodeToString(t.PromptDigest[:])),
	})
}
