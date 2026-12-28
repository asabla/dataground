package main

import (
	"errors"

	"github.com/asabla/dataground/internal/security/canaryprofile"
)

const governedOpenShellVersion = canaryprofile.OpenShellVersion

// Only reviewed worker profiles select a release. Local qualification and
// standalone diagnostics cannot change the version checked by the provider.
type governedProfile string

func (profile governedProfile) openShellVersion() string {
	switch profile {
	case governedCertificationProfile, localRuntimeProfile, strictLocalRuntimeProfile, workspaceLocalRuntimeProfile, ownedWorkspaceRuntimeProfile:
		return governedOpenShellVersion
	default:
		return ""
	}
}

func (profile governedProfile) requiresStrictTopology() bool {
	return profile == strictLocalRuntimeProfile || profile.sourceEnabled()
}

func (profile governedProfile) sourceEnabled() bool {
	return profile == workspaceLocalRuntimeProfile || profile.exportEnabled()
}

func (profile governedProfile) exportEnabled() bool {
	return profile == ownedWorkspaceRuntimeProfile
}

func selectGovernedProfile(lookup environmentLookup) (governedProfile, error) {
	name, found := lookup("DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE")
	if !found {
		name = governedCertificationProfile
	}
	profile := governedProfile(name)
	version := profile.openShellVersion()
	if version == "" {
		return "", errors.New("unsupported development runtime profile")
	}
	if asserted, configured := lookup("DATAGROUND_OPENSHELL_EXPECTED_VERSION"); configured && asserted != version {
		return "", errors.New("DATAGROUND_OPENSHELL_EXPECTED_VERSION must match the accepted governed development release")
	}
	return profile, nil
}

func (config workerConfig) governedProfile() governedProfile {
	if config.localAcceptance != nil {
		return config.localAcceptance.profile
	}
	return governedCertificationProfile
}
