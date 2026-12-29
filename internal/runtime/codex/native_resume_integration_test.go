package codex_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
)

func TestNativeCodexCheckpointResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	first, workspace, fixture := newNativeFixtureProcess(t, ctx)
	binary := os.Getenv("DATAGROUND_TEST_CODEX_SESSION_BINARY")
	workspaceDigest, err := codex.OfflineWorkspaceDigest(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	scope := codex.OfflineScope{IsolationDomainID: "synthetic-domain", SessionID: "synthetic-session", WorkingDir: workspace, WorkspaceDigest: workspaceDigest, RuntimeDigest: nativeBinaryDigest(t, binary)}
	session, err := codex.NewOfflineSession(ctx, first, scope)
	if err != nil {
		t.Fatal("open", err)
	}
	defer session.Close()
	if _, err := session.Checkpoint(ctx); !errors.Is(err, codex.ErrCheckpoint) {
		t.Fatal("empty checkpoint", err)
	}
	request := dgruntime.StartRequest{Prompt: "Synthetic turn before checkpoint", Model: "gpt-5.4", WorkingDir: workspace}
	writeSessionFixture(t, fixture, 1, "Synthetic response one.")
	turn, err := session.StartTurn(ctx, request)
	if err != nil {
		t.Fatal("start", err)
	}
	if err := turn.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Checkpoint(ctx); !errors.Is(err, dgruntime.ErrTurnEventsPending) {
		t.Fatal("checkpoint with undrained events", err)
	}
	observeNativeSessionTurn(t, ctx, turn)
	checkpoint, err := session.Checkpoint(ctx)
	if err != nil {
		t.Fatal("checkpoint", err)
	}
	if _, err := session.StartTurn(ctx, request); !errors.Is(err, dgruntime.ErrClosed) {
		t.Fatal("original process remained usable", err)
	}
	select {
	case <-first.done:
	default:
		t.Fatal("old process still running")
	}
	first.input.mu.Lock()
	thread, reads := first.input.thread, first.input.reads
	first.input.mu.Unlock()
	if thread == "" || reads != 1 {
		t.Fatal("missing history verification")
	}
	if _, err := json.Marshal(checkpoint); !errors.Is(err, codex.ErrCheckpoint) || fmt.Sprintf("%#v", checkpoint) != "[offline checkpoint]" {
		t.Fatal("checkpoint leaked native routing state")
	}
	second, _, _ := launchNativeFixture(t, ctx, binary, filepath.Dir(workspace))
	for _, change := range []func(*codex.OfflineScope){
		func(s *codex.OfflineScope) { s.IsolationDomainID = "other" },
		func(s *codex.OfflineScope) { s.SessionID = "other" },
		func(s *codex.OfflineScope) { s.WorkspaceDigest[0] ^= 1 },
		func(s *codex.OfflineScope) { s.RuntimeDigest[0] ^= 1 },
		func(s *codex.OfflineScope) { s.WorkingDir = "/other" },
	} {
		other := scope
		change(&other)
		if _, err := codex.ResumeOfflineSession(ctx, second, other, checkpoint); !errors.Is(err, codex.ErrCheckpoint) {
			t.Fatal("resume crossed scope", err)
		}
	}
	copyCheckpoint := checkpoint
	resumed, err := codex.ResumeOfflineSession(ctx, second, scope, checkpoint)
	if err != nil {
		t.Fatal("resume", err)
	}
	defer resumed.Close()
	if _, err := codex.ResumeOfflineSession(ctx, second, scope, copyCheckpoint); !errors.Is(err, codex.ErrCheckpoint) {
		t.Fatal("checkpoint consumed twice", err)
	}
	second.input.mu.Lock()
	valid := second.input.initializations == 1 && second.input.resumes == 1 && second.input.thread == thread && second.input.turns == 0 && second.input.threads == 0
	second.input.mu.Unlock()
	if !valid {
		t.Fatal("resume started a new thread or replayed input")
	}
	request.Prompt = "Synthetic turn after checkpoint"
	writeSessionFixture(t, fixture, 2, "Synthetic response two.")
	next, err := resumed.StartTurn(ctx, request)
	if err != nil {
		t.Fatal("next", err)
	}
	events := observeNativeSessionTurn(t, ctx, next)
	messages := 0
	for i, event := range events {
		if event.Sequence != uint64(i+1) {
			t.Fatal("resumed turn sequence drift")
		}
		if event.Type == "output.message.completed" {
			messages++
			if event.Payload["text"] != "Synthetic response two." {
				t.Fatal("prior response leaked into new turn")
			}
		}
	}
	if messages != 1 {
		t.Fatal("missing resumed response")
	}
	if _, err := resumed.Checkpoint(ctx); err != nil {
		t.Fatal("second checkpoint", err)
	}
	second.input.mu.Lock()
	defer second.input.mu.Unlock()
	if second.input.scopeChanged || second.input.turns != 1 || second.input.reads != 1 || second.input.thread != thread {
		t.Fatal("native history forked")
	}
}

func TestOfflineResumeRejectsChangedThreadAndHistory(t *testing.T) {
	for _, change := range []string{"history", "identity", "network", "approval", "version", "workspace", "provider", "ephemeral", "incomplete"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			scope := codex.OfflineScope{IsolationDomainID: "synthetic", SessionID: "session", WorkingDir: "/sandbox", RuntimeDigest: [32]byte{1}, WorkspaceDigest: [32]byte{2}}
			history := map[string]any{"id": "turn-1", "status": "completed", "items": []string{"synthetic"}}
			thread := map[string]any{"id": "thread", "ephemeral": false, "modelProvider": "dataground_session_fixture", "cwd": scope.WorkingDir, "cliVersion": "0.117.0", "status": map[string]string{"type": "idle"}, "turns": []any{}}
			sandbox := map[string]any{"type": "readOnly", "networkAccess": false}
			response := map[string]any{"thread": thread, "model": "gpt-5.4", "modelProvider": "dataground_session_fixture", "cwd": scope.WorkingDir, "sandbox": sandbox, "approvalPolicy": "never", "approvalsReviewer": "user"}
			original := newScriptedSession(t, func(server *scriptServer) {
				initial := server.read()
				server.requireMethod(initial, "initialize")
				server.respond(initial.ID, map[string]any{})
				server.requireMethod(server.read(), "initialized")
				start := server.read()
				server.requireMethod(start, "thread/start")
				server.respond(start.ID, response)
				turn := server.read()
				server.requireMethod(turn, "turn/start")
				server.acceptTurnStart(turn.ID, "thread", "turn-1")
				server.notify("turn/completed", map[string]any{"threadId": "thread", "turn": history})
				read := server.read()
				server.requireMethod(read, "thread/read")
				thread["turns"] = []any{history}
				server.respond(read.ID, map[string]any{"thread": thread})
			})
			session, err := codex.NewOfflineSession(ctx, original, scope)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			turn, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Synthetic fixture", Model: "gpt-5.4", WorkingDir: scope.WorkingDir})
			if err != nil {
				t.Fatal(err)
			}
			observeNativeSessionTurn(t, ctx, turn)
			checkpoint, err := session.Checkpoint(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := original.scriptError(); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "history":
				history["items"] = []string{"other"}
			case "identity":
				thread["id"] = "other"
			case "network":
				sandbox["networkAccess"] = true
			case "approval":
				response["approvalPolicy"] = "on-request"
			case "version":
				thread["cliVersion"] = "0.116.0"
			case "workspace":
				thread["cwd"] = "/other"
			case "provider":
				thread["modelProvider"] = "other"
			case "ephemeral":
				thread["ephemeral"] = true
			case "incomplete":
				history["status"] = "inProgress"
			}
			next := newScriptedSession(t, func(server *scriptServer) {
				initial := server.read()
				server.requireMethod(initial, "initialize")
				server.respond(initial.ID, map[string]any{})
				server.requireMethod(server.read(), "initialized")
				resume := server.read()
				server.requireMethod(resume, "thread/resume")
				server.respond(resume.ID, response)
			})
			if _, err := codex.ResumeOfflineSession(ctx, next, scope, checkpoint); !errors.Is(err, codex.ErrCheckpoint) {
				t.Fatal("accepted changed checkpoint", err)
			}
			if err := next.scriptError(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-next.done:
			default:
				t.Fatal("rejected process left open")
			}
		})
	}
}

func nativeBinaryDigest(t *testing.T, binary string) [32]byte {
	t.Helper()
	file, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	hasher := sha256.New()
	_, err = io.Copy(hasher, file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(hasher.Sum(nil))
}
