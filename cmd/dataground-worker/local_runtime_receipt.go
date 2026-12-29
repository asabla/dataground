package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"time"
)

type receiptObject map[string]json.RawMessage

// Struct decoding folds case and can merge duplicate scopes. Read each name
// before decoding its value so even escaped spellings cannot overwrite a pin.
func readReceiptObject(data []byte) (receiptObject, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}
	fields := make(receiptObject)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, false
		}
		if _, exists := fields[key]; exists {
			return nil, false
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, false
		}
		fields[key] = value
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, false
	}
	_, err := decoder.Token()
	return fields, err == io.EOF
}

func (fields receiptObject) take(key string) json.RawMessage {
	value := fields[key]
	delete(fields, key)
	return value
}

func (fields receiptObject) matches(pins map[string]string) bool {
	if len(fields) != len(pins) {
		return false
	}
	for key, expected := range pins {
		var value string
		if json.Unmarshal(fields[key], &value) != nil || value != expected {
			return false
		}
	}
	return true
}

func (config localRuntimeAcceptanceConfig) receiptPins() map[string]string {
	pins := map[string]string{
		"profile": string(config.profile), "image": config.image, "model": config.model,
		"deploymentScope": "loopback-development-only",
	}
	if strict := config.strict; strict != nil {
		pins["supervisorImage"] = strict.supervisorImage
		pins["supervisorLocalImageId"] = strict.topology.SupervisorLocalImageID
		pins["gatewayConfigSHA256"] = strict.topology.GatewayConfigSHA256
		pins["enforcementDigest"] = strictLocalEnforcementDigest
	}
	if config.profile.sourceEnabled() {
		pins["workspaceSourceContract"] = "dataground.workspace-source-materialization/v1"
	}
	if config.profile.exportEnabled() {
		pins["nativeOwnerContract"] = "dataground.native-owner/v1"
		pins["workspaceChangesContract"] = "dataground.workspace-changes/v1"
	}
	return pins
}

func (config localRuntimeAcceptanceConfig) verifyReceipt(output []byte, now time.Time) (localRuntimeAcceptanceProof, error) {
	fields, ok := readReceiptObject(output)
	if !ok || string(fields.take("certificationEligible")) != "false" {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	scope, ok := readReceiptObject(fields.take("scope"))
	if !ok || !scope.matches(map[string]string{
		"isolationDomainId": config.target.isolationDomainID,
		"serviceId":         config.target.serviceID,
		"revisionId":        config.target.revisionID,
	}) {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	var id, expiresAt string
	var generation uint64
	if json.Unmarshal(fields.take("acceptanceId"), &id) != nil ||
		json.Unmarshal(fields.take("generation"), &generation) != nil ||
		json.Unmarshal(fields.take("expiresAt"), &expiresAt) != nil ||
		!fields.matches(config.receiptPins()) {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	expires, err := time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil || !now.Before(expires) ||
		!localAcceptanceIDPattern.MatchString(id) || slices.Contains(config.rejectedIDs, id) ||
		generation < config.minimumGeneration || generation > maximumSafeJSONInteger {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	return localRuntimeAcceptanceProof{acceptanceID: id, generation: generation, expiresAt: expires}, nil
}
