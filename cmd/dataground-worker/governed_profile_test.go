package main

import "testing"

func TestGovernedSelectionBindsOneProfileAcrossWorkerAndPublication(t *testing.T) {
	_, _, values := ownedWorkspaceFixture(t)
	for _, test := range []struct {
		name                   string
		strict, source, export bool
	}{
		{governedCertificationProfile, false, false, false},
		{localRuntimeProfile, false, false, false},
		{strictLocalRuntimeProfile, true, false, false},
		{workspaceLocalRuntimeProfile, true, true, false},
		{ownedWorkspaceRuntimeProfile, true, true, true},
	} {
		profile, err := selectGovernedProfile(mapEnvironment(map[string]string{
			"DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE": test.name,
			"DATAGROUND_OPENSHELL_EXPECTED_VERSION":  governedOpenShellVersion,
		}))
		if err != nil || string(profile) != test.name || profile.openShellVersion() != governedOpenShellVersion || profile.requiresStrictTopology() != test.strict || profile.sourceEnabled() != test.source || profile.exportEnabled() != test.export {
			t.Fatalf("unexpected requirements for %s", test.name)
		}
	}
	for _, publication := range []bool{false, true} {
		reads := 0
		lookup := func(name string) (string, bool) {
			if name == "DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE" {
				reads++
				if reads > 1 {
					return localRuntimeProfile, true
				}
			}
			value, ok := values[name]
			return value, ok
		}
		if publication {
			cfg, err := loadDevelopmentPublication(publicationArguments(), lookup)
			if err != nil || cfg.acceptance.profile != ownedWorkspaceRuntimeProfile {
				t.Fatal("publication profile changed", err)
			}
		} else {
			cfg, err := loadWorkerConfig(lookup)
			if err != nil || cfg.governedProfile() != ownedWorkspaceRuntimeProfile {
				t.Fatal("worker profile changed", err)
			}
		}
		if reads != 1 {
			t.Fatal("profile read more than once")
		}
	}
	values["DATAGROUND_OPENSHELL_EXPECTED_VERSION"] = "0.1.14"
	if _, err := loadDevelopmentPublication(publicationArguments(), mapEnvironment(values)); err == nil {
		t.Fatal("publication ignored release mismatch")
	}
}

func TestLocalAcceptanceCannotInferAProfileFromTopology(t *testing.T) {
	cfg := strictAcceptanceConfig(t)
	for _, name := range []governedProfile{"", standalone0114Profile, governedCertificationProfile, localRuntimeProfile} {
		cfg.profile = name
		if cfg.valid() {
			t.Fatalf("strict topology accepted under %q", name)
		}
	}
	cfg.profile = ownedWorkspaceRuntimeProfile
	cfg.strict = nil
	if cfg.valid() {
		t.Fatal("missing topology downgraded the profile")
	}
}
