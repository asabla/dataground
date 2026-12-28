package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/persistence"
)

func TestSelectAPIStartupValidatesOIDCPrerequisites(t *testing.T) {
	environment := map[string]string{
		"DATAGROUND_API_SECURITY_CONFIG_FILE":         "oidc.json",
		"DATAGROUND_DATABASE_URL":                     "database-fixture",
		"DATAGROUND_RELEASE_CERTIFICATION_FILE":       "certification.json",
		"DATAGROUND_RELEASE_CERTIFICATION_TRUST_FILE": "trust.json",
	}
	lookup := func(key string) (string, bool) { value, ok := environment[key]; return value, ok }
	selection, err := selectAPIStartup(defaultAddress, lookup)
	if err != nil || selection.oidc == nil || selection.databaseURL != "database-fixture" {
		t.Fatalf("valid startup selection failed: %v", err)
	}

	for _, test := range []struct {
		set, value, address, want string
	}{
		{address: "0.0.0.0:8082", want: "loopback"},
		{set: "DATAGROUND_API_SECURITY_CONFIG_FILE", want: "must not be empty"},
		{set: "DATAGROUND_DEVELOPMENT_BEARER_TOKEN", value: "fixture", want: "cannot be configured in OIDC mode"},
		{set: "DATAGROUND_RELEASE_CERTIFICATION_TRUST_FILE", want: "certification and trust profile"},
		{set: "DATAGROUND_DATABASE_URL", want: "required in OIDC mode"},
	} {
		address := test.address
		if address == "" {
			address = defaultAddress
		}
		lookup := func(key string) (string, bool) {
			if key == test.set {
				return test.value, true
			}
			value, ok := environment[key]
			return value, ok
		}
		if _, err := selectAPIStartup(address, lookup); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("startup error = %v, want %q", err, test.want)
		}
	}
}

func TestAPIDatabaseOwnershipTransfersOnlyOnSuccessfulAssembly(t *testing.T) {
	repository := &persistence.Repository{}
	closures := 0
	database := apiDatabase{repository: repository, close: func() { closures++ }}
	rejected := errors.New("handler rejected its configuration")
	runtime, err := database.compose(func(received *persistence.Repository) (*apiRuntime, error) {
		if received != repository {
			t.Fatal("assembly received another repository")
		}
		return nil, rejected
	})
	if runtime != nil || !errors.Is(err, rejected) || closures != 1 {
		t.Fatalf("failed assembly: runtime %v, error %v, closures %d", runtime != nil, err, closures)
	}

	runtime, err = database.compose(func(*persistence.Repository) (*apiRuntime, error) {
		return &apiRuntime{}, nil
	})
	if err != nil || closures != 1 {
		t.Fatalf("successful assembly: error %v, closures %d", err, closures)
	}
	runtime.Close()
	runtime.Close()
	if closures != 2 {
		t.Fatalf("runtime must release its database once: closures %d", closures)
	}
}
