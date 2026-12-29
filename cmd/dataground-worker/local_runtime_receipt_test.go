package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/execution/runtimeevidence"
)

func TestLocalAcceptanceRejectsAmbiguousReceiptBeforeDeployment(t *testing.T) {
	config, _, _ := ownedWorkspaceFixture(t)
	encoded, err := json.Marshal(ownedAcceptanceReceipt(*config.localAcceptance))
	if err != nil {
		t.Fatal(err)
	}
	valid := string(encoded)
	for _, tc := range []struct{ name, from, to string }{
		{"duplicate ID", `"acceptanceId":`, `"acceptanceId":"rtlocal_00000000000000000000","acceptanceId":`},
		{"escaped duplicate", `"generation":`, `"gener\u0061tion":0,"generation":`},
		{"duplicate flag", `"certificationEligible":`, `"certificationEligible":true,"certificationEligible":`},
		{"duplicate nested scope", `"revisionId":`, `"revisionId":"other","revisionId":`},
		{"split scope", `"scope":{`, `"scope":{"serviceId":"other"},"scope":{`},
		{"alternate case", `"profile":`, `"Profile":`},
		{"nested alternate case", `"serviceId":`, `"ServiceId":`},
		{"conflicting helper", `"nativeOwnerContract":`, `"nativeOwnerContract":null,"nativeOwnerContract":`},
		{"unknown scope field", `"scope":{`, `"scope":{"extra":0,`},
		{"null flag", `"certificationEligible":false`, `"certificationEligible":null`},
		{"missing flag", `"certificationEligible":false,`, ``},
		{"trailing value", "", "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(valid, tc.from, tc.to, 1)
			if tc.from == "" {
				changed = valid + tc.to
			}
			if changed == valid {
				t.Fatal("fixture field missing")
			}
			checker := &localRuntimeAcceptanceChecker{config: *config.localAcceptance,
				run: func(context.Context, string, []string, []string) ([]byte, error) { return []byte(changed), nil },
				observe: func(runtimeevidence.ObservedDockerTopologyConfig) (runtimeDeploymentObservation, error) {
					t.Fatal("ambiguous receipt reached deployment")
					return nil, nil
				},
			}
			if err := checker.Check(t.Context()); err != ErrRuntimeCertificationUnavailable {
				t.Fatal("ambiguous receipt accepted")
			}
		})
	}
}
