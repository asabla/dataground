package codex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/runtime/codex"
)

type recoveryInput struct {
	Fixture   supervisorFixture
	Fence     authz.OwnerFence
	Signature [64]byte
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
// container. Only the disposable workspace, home and database survive.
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
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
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
	validID := regexp.MustCompile(`^[a-f0-9]{64}$`)
	scratch := docker("volume", "create")
	if !validID.MatchString(scratch) {
		t.Fatal("unexpected volume identity")
	}
	defer cleanup("volume", "rm", scratch)
	create := func(stage string) string {
		t.Helper()
		id := docker("create", "-i", "--network", "none", "--read-only", "--restart=no",
			"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
			"--mount", "type=volume,source="+scratch+",target=/tmp",
			"--mount", "type=volume,source="+socket+",target=/run/fixture-db,readonly",
			"--mount", "type=bind,source="+executable+",target=/opt/dataground-session-tests,readonly",
			"--env", "DATAGROUND_TEST_CHECKPOINT_DATABASE_URL", "--env", "DATAGROUND_TEST_CODEX_SESSION_BINARY",
			"--env", "DATAGROUND_CHECKPOINT_STAGE="+stage,
			"--entrypoint", "/opt/dataground-session-tests", image, "-test.run=^TestNativeCodexDurableCheckpoint$", "-test.timeout=100s")
		if !validID.MatchString(id) {
			t.Fatal("unexpected container identity")
		}
		return id
	}
	fixture, private := newSupervisorFixture(t)
	defer clear(private)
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
	victim := create("victim")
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
	var notice launchNotice
	if err := json.NewDecoder(io.LimitReader(stdout, 4096)).Decode(&notice); err != nil ||
		notice.Launch.Target != fixture.target() || !notice.Scope.MatchesLaunchForTest(notice.Launch) ||
		notice.Scope.WorkingDir != "/tmp/"+fixture.Scope.SessionID+"/workspace" {
		t.Fatal("missing exact retained launch")
	}
	// An EOF or a disconnected Docker client is not evidence. Confirm
	// terminal state for this private PID namespace and remove it before signing.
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
	input.Fixture.Scope = notice.Scope
	input.Fence = authz.OwnerFence{Target: notice.Launch.Target, AttemptID: notice.Launch.AttemptID, Binding: notice.Launch.Binding}
	input.Signature = signFence(t, private, input.Fence)
	replacement := create("recovery")
	defer cleanup("rm", "-fv", replacement)
	out, err := start(replacement).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "PASS" {
		t.Fatalf("container recovery failed: %v", err)
	}
}
