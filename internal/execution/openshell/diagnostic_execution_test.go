package openshell

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

func TestLocalDiagnosticCreationRetainsOrdinaryImageAndAdmissionDenials(t *testing.T) {
	for _, change := range []string{"ordinary-create", "mutable-image", "scope", "policy", "profile", "placement", "version", "driver", "endpoint"} {
		t.Run(change, func(t *testing.T) {
			provider, runner, placement, policy, digest := preparedProvider(t, nil)
			request := createRequest(placement, policy, digest)
			request.Image = "sha256:" + strings.Repeat("a", 64)
			create := provider.CreateLocalDiagnostic
			switch change {
			case "ordinary-create":
				create = provider.Create
			case "mutable-image":
				request.Image = "candidate:latest"
			case "scope":
				request.IsolationDomainID = "iso-b"
			case "policy":
				request.PolicyDigest = "sha256:" + strings.Repeat("0", 64)
			case "profile":
				request.ProviderProfiles = []string{"unregistered"}
			case "placement":
				request.OperationID = "different-operation"
			case "version":
				provider.expected = "0.0.87"
			case "driver", "endpoint":
				provider.store = execution.NewMemoryStateStore()
				registration := execution.GatewayRegistration{IsolationDomainID: "iso-a", ID: "gateway-a", Driver: "docker", Endpoint: runtimeSSHGatewayEndpoint, Capabilities: []string{"codex.app-server"}}
				if change == "driver" {
					registration.Driver = "kubernetes"
				} else {
					registration.Endpoint = "https://gateway.example.invalid"
				}
				if _, err := provider.RegisterGateway(context.Background(), registration); err != nil {
					t.Fatal(err)
				}
				var err error
				request.Placement, err = provider.SelectGateway(context.Background(), execution.PlacementRequest{IsolationDomainID: "iso-a", OperationID: "op-a", RequiredCapabilities: []string{"codex.app-server"}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := create(context.Background(), request); err == nil {
				t.Fatal("invalid diagnostic boundary was accepted")
			}
			if len(runner.calls) != 0 {
				t.Fatal("invalid diagnostic boundary reached an external provider effect")
			}
		})
	}
}

func TestLocalDiagnosticCreationPreservesExactImageAndObservesReplay(t *testing.T) {
	runner := &scriptedRunner{results: []scriptedResult{{result: CommandResult{Stdout: []byte("[]")}}, {result: CommandResult{}}}}
	provider, _, placement, policy, digest := preparedProvider(t, runner)
	request := createRequest(placement, policy, digest)
	request.Image = "sha256:" + strings.Repeat("a", 64)
	created, err := provider.CreateLocalDiagnostic(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 2 || !containsSequence(runner.calls[1].args, "--from", request.Image) {
		t.Fatal("local image identity was changed")
	}
	runner.results = []scriptedResult{{result: CommandResult{Stdout: []byte(`[{"name":"` + sandboxName(request.IsolationDomainID, request.OperationID) + `","phase":"Ready","labels":{"` + createLabel + `":"` + fingerprintCreate(request, nil) + `"}}]`)}}}
	replayed, err := provider.CreateLocalDiagnostic(context.Background(), request)
	if err != nil || replayed.ID != created.ID || replayed.State != "ready" {
		t.Fatalf("replay = %#v, %v", replayed, err)
	}
	if len(runner.calls) != 3 || containsSequence(runner.calls[2].args, "sandbox", "create") {
		t.Fatal("diagnostic replay repeated sandbox creation")
	}
}

func TestWorkspaceDiagnosticRequiresExactReleaseAndStrictPolicy(t *testing.T) {
	policy, err := os.ReadFile("../../../deploy/openshell/codex-compatibility/rosetta-runtime-policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"exact", "ordinary", "prior-release", "prefixed", "different-policy", "changed-bytes", "mutable-image", "unbound", "unknown-profile", "cli-mismatch", "gateway-mismatch"} {
		t.Run(mode, func(t *testing.T) {
			provider, runner, placement, otherPolicy, otherDigest := preparedProvider(t, nil)
			provider.expected = canaryprofile.Release0114
			request := createRequest(placement, policy, "sha256:"+canaryprofile.QualificationPolicySHA)
			request.ProviderProfiles = []string{"codex"}
			cli, gateway := "0.1.14", "0.1.14"
			readCalls := 0
			request.Image = "sha256:" + strings.Repeat("a", 64)
			create := provider.CreateLocalDiagnostic
			switch mode {
			case "ordinary":
				create = provider.Create
			case "unbound":
				request.ProviderProfiles = nil
			case "unknown-profile":
				request.ProviderProfiles = []string{"missing"}
			case "cli-mismatch":
				cli, readCalls = "0.1.12", 1
			case "gateway-mismatch":
				gateway, readCalls = "0.1.12", 2
			case "prior-release":
				provider.expected = canaryprofile.Release0112
			case "prefixed":
				provider.expected = "v" + canaryprofile.Release0114
			case "different-policy":
				request.Policy, request.PolicyDigest = otherPolicy, otherDigest
			case "changed-bytes":
				request.Policy[0] ^= 1
			case "mutable-image":
				request.Image = "candidate:latest"
			}
			runner.results = []scriptedResult{
				{result: CommandResult{Stdout: []byte("openshell " + cli)}},
				{result: CommandResult{Stdout: []byte(`{"server":"http://127.0.0.1:8080","status":"connected","version":"` + gateway + `"}`)}},
				{result: CommandResult{Stdout: []byte(`{"sandboxes":[],"next_page_token":""}`)}},
				{result: CommandResult{}},
			}
			_, err := create(t.Context(), request)
			if mode != "exact" {
				if err == nil || len(runner.calls) != readCalls {
					t.Fatal("unapproved fixture advanced beyond preflight")
				}
				return
			}
			if err != nil || len(runner.calls) != 4 || !containsSequence(runner.calls[3].args, "--workspace", "default", "sandbox", "create") ||
				!containsSequence(runner.calls[3].args, "--from", request.Image) || !containsSequence(runner.calls[3].args, "--provider", "codex") {
				t.Fatal("workspace diagnostic lost the exact candidate or workspace", err)
			}
		})
	}
}
