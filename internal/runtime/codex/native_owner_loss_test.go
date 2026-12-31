package codex_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/runtime/codex"
)

const (
	beforeObservation = "before-commit"
	afterObservation  = "after-commit"
)

type recoveryInput struct {
	WriteFailure   string
	EvidenceDigest [32]byte
	CrashAt        string
	Fixture        supervisorFixture
	Fence          authz.OwnerFence
	Signature      [64]byte
}

// Only the scope and launch reference cross this pipe. The witness private
// key and Docker control socket stay outside both candidate containers.
type launchNotice struct {
	Scope  codex.OfflineScope
	Launch codex.OfflineLaunch
}

func awaitContainerLoss(t *testing.T, ctx context.Context, scope codex.OfflineScope, owner *codex.OfflineProcessOwner, unused *nativeSessionProcess) {
	t.Helper()
	ref, err := owner.RetainedLaunchForTest()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(launchNotice{scope, ref}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-unused.done:
		t.Fatal("native process exited before owner loss")
	case <-ctx.Done():
		t.Fatal("owner loss was never injected")
	}
}

// Run from the CI host with the exact test executable mounted in each
// container. Host loss also replaces the PostgreSQL primary. Only a second
// container on the same simulated host may retain its private volume.
func TestNativeCodexContainerLoss(t *testing.T) {
	image := os.Getenv("DATAGROUND_TEST_RECOVERY_IMAGE")
	if image == "" {
		t.Skip("requires disposable recovery containers")
	}
	socket := os.Getenv("DATAGROUND_TEST_RECOVERY_SOCKET")
	if !regexp.MustCompile(`^sha256:[a-f0-9]{64}$`).MatchString(image) ||
		!regexp.MustCompile(`^dg-recovery-[a-zA-Z0-9-]+-socket$`).MatchString(socket) ||
		os.Getenv("DATAGROUND_TEST_CHECKPOINT_DATABASE_URL") == "" || os.Getenv("DATAGROUND_TEST_CODEX_SESSION_BINARY") == "" {
		t.Fatal("missing pinned recovery fixture")
	}
	for _, scenario := range []string{
		"retained-scratch", "fresh-host", "lost-followup-worker",
		beforeObservation, afterObservation,
		beforeObservation + "-lost-workspace", afterObservation + "-lost-workspace",
		beforeObservation + "-lost-host", afterObservation + "-lost-host",
		uncommittedWrite, lostCommitReply,
	} {
		t.Run(scenario, func(t *testing.T) { exerciseContainerLoss(t, image, socket, scenario) })
	}
}

func exerciseContainerLoss(t *testing.T, image, socket, scenario string) {
	freshHost := scenario != "retained-scratch"
	point, loseHost := strings.CutSuffix(scenario, "-lost-host")
	point, loseWorkspace := strings.CutSuffix(point, "-lost-workspace")
	var failure string
	if scenario == uncommittedWrite || scenario == lostCommitReply {
		point, loseHost, failure = afterObservation, true, scenario
	}
	loseBoth := point == beforeObservation || point == afterObservation
	retainDestination := loseBoth && !loseWorkspace && !loseHost
	timeout := 2 * time.Minute
	if loseHost {
		timeout += time.Minute
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "docker", args...).Output()
		if err != nil {
			t.Fatalf("docker %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	// Only IDs created here may be killed or removed. Cleanup has a fresh
	// deadline even if the scenario itself times out.
	cleanup := func(args ...string) {
		deadline, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := exec.CommandContext(deadline, "docker", args...).Run(); err != nil {
			t.Errorf("fixture cleanup: %v", err)
		}
	}
	var pair *recoveryPostgres
	if loseHost {
		pair = startRecoveryPostgres(t, ctx, docker, cleanup)
		socket = pair.primary.socket
	}
	validID := regexp.MustCompile(`^[a-f0-9]{64}$`)
	var volume string
	if !freshHost || retainDestination {
		volume = docker("volume", "create")
		if !validID.MatchString(volume) {
			t.Fatal("unexpected volume identity")
		}
		defer cleanup("volume", "rm", volume)
	}
	create := func(stage string) string {
		t.Helper()
		scratchFlag, scratch := "--tmpfs", "/tmp:rw,exec,size=256m"
		if !freshHost || (retainDestination && stage != "victim") {
			scratchFlag, scratch = "--mount", "type=volume,source="+volume+",target=/tmp"
		}
		args := []string{"create", "-i", "--network", "none", "--read-only", "--restart=no",
			"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
			scratchFlag, scratch,
			"--mount", "type=volume,source=" + socket + ",target=/run/fixture-db,readonly",
			"--mount", "type=bind,source=" + executable + ",target=/opt/dataground-session-tests,readonly",
			"--env", "DATAGROUND_TEST_CHECKPOINT_DATABASE_URL", "--env", "DATAGROUND_TEST_CODEX_SESSION_BINARY",
			"--env", "DATAGROUND_CHECKPOINT_STAGE=" + stage,
			"--entrypoint", "/opt/dataground-session-tests", image, "-test.run=^TestNativeCodexDurableCheckpoint$", "-test.timeout=100s"}
		id := docker(args...)
		if !validID.MatchString(id) {
			t.Fatal("unexpected container identity")
		}
		return id
	}
	fixture, private := newSupervisorFixture(t)
	defer clear(private)
	fixture.LoseWorker = scenario == "lost-followup-worker"
	if freshHost {
		fixture.Route = authz.HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: fixture.Witness}
		fixture.Host = fixture.Route.Source
	}
	input := recoveryInput{Fixture: fixture}
	start := func(id string) *exec.Cmd {
		t.Helper()
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { clear(data) })
		cmd := exec.CommandContext(ctx, "docker", "start", "-ai", id)
		cmd.Stdin = bytes.NewReader(data)
		return cmd
	}
	killAtBarrier := func(stage string, ready func(*json.Decoder) bool) {
		t.Helper()
		victim := create(stage)
		removed := false
		defer func() {
			if !removed {
				cleanup("rm", "-fv", victim)
			}
		}()
		cmd := start(victim)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		joined := false
		defer func() {
			if !joined {
				cancel()
				_ = cmd.Wait()
			}
		}()
		if !ready(json.NewDecoder(io.LimitReader(stdout, 4096))) {
			t.Fatalf("missing %s loss barrier", stage)
		}
		// An EOF or a disconnected Docker client is not evidence. Confirm
		// terminal state and remove the private PID namespace before replacement.
		if docker("kill", "--signal=KILL", victim) != victim {
			t.Fatal("unconfirmed kill")
		}
		waitErr := cmd.Wait()
		joined = true
		if waitErr == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 137 {
			t.Fatal("owner did not exit on SIGKILL")
		}
		const fields = "{{.Id}} {{.Image}} {{.State.Status}} {{.State.ExitCode}} {{.RestartCount}} {{.HostConfig.RestartPolicy.Name}} {{.HostConfig.NetworkMode}}"
		if docker("inspect", "--type", "container", "--format", fields, victim) != victim+" "+image+" exited 137 0 no none" {
			t.Fatal("unexpected terminal container state")
		}
		if docker("rm", "-v", victim) != victim {
			t.Fatal("unconfirmed owner removal")
		}
		removed = true
	}
	runStage := func(stage string) {
		t.Helper()
		id := create(stage)
		defer cleanup("rm", "-fv", id)
		out, err := start(id).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "PASS" {
			t.Fatalf("container %s failed: %v", stage, err)
		}
	}
	var notice launchNotice
	killAtBarrier("victim", func(decoder *json.Decoder) bool {
		return decoder.Decode(&notice) == nil && notice.Launch.HostID == fixture.Host &&
			notice.Launch.Target == fixture.target() && notice.Scope.MatchesLaunchForTest(notice.Launch) &&
			notice.Scope.WorkingDir == "/tmp/"+fixture.Scope.SessionID+"/workspace"
	})
	input.Fixture.Scope = notice.Scope
	input.Fence = authz.OwnerFence{Target: notice.Launch.Target, AttemptID: notice.Launch.AttemptID, Binding: notice.Launch.Binding}
	if freshHost {
		input.Fixture.Host = fixture.Route.Destination
		msg, err := input.Fence.HostSigningBytes(fixture.Route)
		if err != nil {
			t.Fatal(err)
		}
		input.Signature = [64]byte(ed25519.Sign(private, msg))
		if !loseHost {
			clear(private)
		}
	} else {
		input.Signature = signFence(t, private, input.Fence)
	}
	stage := "recovery"
	if loseBoth {
		input.CrashAt = point
		var signal captureNotice
		killAtBarrier(stage, func(decoder *json.Decoder) bool {
			return decoder.Decode(&signal) == nil && signal.Fence.Target == fixture.target() && signal.Point == point &&
				signal.Fence.Binding == notice.Launch.Binding && signal.Fence.AttemptID != notice.Launch.AttemptID
		})
		input.EvidenceDigest = signal.EvidenceDigest
		input.Fence = signal.Fence
		if loseHost {
			// The runner selects the successor only after confirming removal of
			// the exact destination container. Neither victim sees this placement.
			next := authz.HostRoute{Source: fixture.Route.Destination, Destination: identity.New("hst"), WitnessKey: fixture.Witness}
			msg, err := signal.Fence.FollowupSigningBytes(fixture.followupTarget(t), fixture.Route, next.Destination)
			if err != nil {
				t.Fatal(err)
			}
			input.Signature = [64]byte(ed25519.Sign(private, msg))
			clear(private)
			input.Fixture.PriorRoute = fixture.Route
			input.Fixture.Route = next
			input.Fixture.Host = next.Destination
		}
		// Only the replacement knows whether the private volume survived.
		input.Fixture.RecordedOnly = loseWorkspace || loseHost
		stage = "reconcile"
	}
	if loseHost {
		pair.pauseReplay(t, ctx)
		runStage("fence")
		// The replacement cannot replay the witness import.
		input.Signature = [64]byte{}
		if failure == "" {
			socket = pair.promote(t, ctx)
		} else {
			input.WriteFailure = failure
			id := create("inflight")
			defer cleanup("rm", "-fv", id)
			socket = pair.interruptWrite(t, ctx, start(id), failure)
			stage = "retry"
		}
	}
	runStage(stage)
}
