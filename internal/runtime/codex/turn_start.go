package codex

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func normalizeStartRequest(request dgruntime.StartRequest) (dgruntime.StartRequest, error) {
	if request.Prompt == "" {
		return dgruntime.StartRequest{}, errors.New("runtime prompt is required")
	}
	if request.QuestionMode == "" {
		request.QuestionMode = dgruntime.QuestionDisabled
	}
	if (request.QuestionMode != dgruntime.QuestionDisabled && request.QuestionMode != dgruntime.QuestionInteractive) ||
		(request.QuestionMode == dgruntime.QuestionDisabled && request.QuestionTimeout != 0) ||
		(request.QuestionMode == dgruntime.QuestionInteractive && (request.QuestionTimeout <= 0 || request.QuestionTimeout > 15*time.Minute)) {
		return dgruntime.StartRequest{}, dgruntime.ErrQuestionMode
	}
	if request.ApprovalMode == "" {
		request.ApprovalMode = dgruntime.ApprovalLocked
	}
	if request.ApprovalMode != dgruntime.ApprovalLocked && request.ApprovalMode != dgruntime.ApprovalInteractive {
		return dgruntime.StartRequest{}, dgruntime.ErrApprovalMode
	}
	if request.SandboxMode == "" {
		request.SandboxMode = dgruntime.SandboxReadOnly
	}
	if request.SandboxMode != dgruntime.SandboxReadOnly && request.SandboxMode != dgruntime.SandboxWorkspaceWrite {
		return dgruntime.StartRequest{}, dgruntime.ErrSandboxMode
	}
	if request.WorkingDir != "" && !validWorkingDirectory(request.WorkingDir) {
		return dgruntime.StartRequest{}, errors.New("runtime working directory must be a clean absolute sandbox path")
	}

	return request, nil
}

func (client *Client) Start(ctx context.Context, request dgruntime.StartRequest) (dgruntime.Turn, error) {
	var err error
	request, err = normalizeStartRequest(request)
	if err != nil {
		return nil, err
	}

	if err := client.claimStandaloneTurn(request); err != nil {
		return nil, err
	}
	if err := client.initialize(ctx, request.QuestionMode); err != nil {
		return nil, err
	}
	if err := client.startThread(ctx, request); err != nil {
		return nil, err
	}
	return client.startTurn(ctx, request)
}

func (client *Client) claimStandaloneTurn(request dgruntime.StartRequest) error {
	client.stateMu.Lock()
	if client.started {
		client.stateMu.Unlock()
		return dgruntime.ErrConcurrentTurn
	}
	client.started = true
	client.approvalMode = request.ApprovalMode
	client.questionMode = request.QuestionMode
	client.questionTimeout = request.QuestionTimeout
	client.stateMu.Unlock()
	return nil
}

func (client *Client) initialize(ctx context.Context, questionMode dgruntime.QuestionMode) error {
	var initialized struct{}
	if err := client.request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "dataground", "title": "DataGround", "version": "0.1.0"},
		"capabilities": map[string]any{"experimentalApi": questionMode == dgruntime.QuestionInteractive},
	}, &initialized); err != nil {
		return err
	}
	return client.notify(ctx, "initialized", nil)
}

func (client *Client) startThread(ctx context.Context, request dgruntime.StartRequest) error {
	threadParams := map[string]any{
		"ephemeral":         true,
		"approvalsReviewer": "user",
		"approvalPolicy":    approvalPolicy(request.ApprovalMode),
		"sandbox":           request.SandboxMode,
	}
	threadConfig := map[string]any{}
	if client.openShellProvider {
		threadParams["modelProvider"] = openShellModelProvider
		threadConfig = openShellProviderConfig()
	}
	// Experimental protocol negotiation alone does not expose request_user_input
	// in the pinned runtime's default execution mode. Bind its feature switch to
	// the normalized request, including an explicit denial of ambient opt-ins.
	threadConfig["features"] = map[string]any{"default_mode_request_user_input": request.QuestionMode == dgruntime.QuestionInteractive}
	threadParams["config"] = threadConfig
	if request.WorkingDir != "" {
		threadParams["cwd"] = request.WorkingDir
	}
	if request.Model != "" {
		threadParams["model"] = request.Model
	}
	var threadResponse struct {
		ModelProvider string `json:"modelProvider"`
		CWD           string `json:"cwd"`
		Thread        struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := client.request(ctx, "thread/start", threadParams, &threadResponse); err != nil {
		return err
	}
	if threadResponse.Thread.ID == "" || (client.sequential && len(threadResponse.Thread.ID) > 256) {
		return client.protocolFailure("thread/start response is missing its identifier")
	}
	if client.openShellProvider && threadResponse.ModelProvider != openShellModelProvider {
		return client.protocolFailure("thread/start did not select the required provider")
	}
	root := request.WorkingDir
	if threadResponse.CWD != "" {
		if !validWorkingDirectory(threadResponse.CWD) || (root != "" && root != threadResponse.CWD) {
			return client.protocolFailure("thread/start workspace does not match")
		}
		root = threadResponse.CWD
	}
	client.stateMu.Lock()
	client.workingDir = root
	client.threadID = threadResponse.Thread.ID
	client.stateMu.Unlock()

	return nil
}

func (client *Client) startTurn(ctx context.Context, request dgruntime.StartRequest) (dgruntime.Turn, error) {
	turnParams := map[string]any{
		"threadId": client.threadID,
		"input":    []map[string]any{{"type": "text", "text": request.Prompt}},
	}
	if request.OutputSchema != nil {
		turnParams["outputSchema"] = request.OutputSchema
	}
	var turnResponse struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := client.request(ctx, "turn/start", turnParams, &turnResponse); err != nil {
		return nil, err
	}
	if turnResponse.Turn.ID == "" || (client.sequential && len(turnResponse.Turn.ID) > 256) || client.retiredTurn(turnResponse.Turn.ID) {
		return nil, client.protocolFailure("turn/start response identifier is invalid")
	}
	client.stateMu.Lock()
	if client.turnID != "" && client.turnID != turnResponse.Turn.ID {
		client.stateMu.Unlock()
		return nil, client.protocolFailure("turn/start response conflicts with the active turn")
	}
	client.turnID = turnResponse.Turn.ID
	client.stateMu.Unlock()
	if client.sequential {
		turn := &sessionTurn{Client: client}
		rand.Read(turn.binding[:])
		return turn, nil
	}
	return client, nil
}
