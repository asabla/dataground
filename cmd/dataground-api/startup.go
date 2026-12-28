package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/asabla/dataground/internal/api"
	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
)

type oidcStartupFiles struct {
	configuration string
	certification string
	trustProfile  string
}

type apiStartupSelection struct {
	databaseURL string
	oidc        *oidcStartupFiles
}

func selectAPIStartup(address string, lookup func(string) (string, bool)) (apiStartupSelection, error) {
	databaseURL, _ := lookup("DATAGROUND_DATABASE_URL")
	selection := apiStartupSelection{databaseURL: databaseURL}
	path, oidc := lookup("DATAGROUND_API_SECURITY_CONFIG_FILE")
	if !oidc {
		return selection, nil
	}
	if path == "" {
		return apiStartupSelection{}, errors.New("DATAGROUND_API_SECURITY_CONFIG_FILE must not be empty")
	}
	if err := requireExplicitLoopbackAddress(address); err != nil {
		return apiStartupSelection{}, err
	}
	if _, exists := lookup("DATAGROUND_DEVELOPMENT_BEARER_TOKEN"); exists {
		return apiStartupSelection{}, errors.New("development bearer credentials cannot be configured in OIDC mode")
	}
	certification, _ := lookup("DATAGROUND_RELEASE_CERTIFICATION_FILE")
	trustProfile, _ := lookup("DATAGROUND_RELEASE_CERTIFICATION_TRUST_FILE")
	if certification == "" || trustProfile == "" {
		return apiStartupSelection{}, errors.New("OIDC mode requires release certification and trust profile files")
	}
	if databaseURL == "" {
		return apiStartupSelection{}, errors.New("DATAGROUND_DATABASE_URL is required in OIDC mode")
	}
	selection.oidc = &oidcStartupFiles{
		configuration: path, certification: certification, trustProfile: trustProfile,
	}
	return selection, nil
}

type apiGovernedTargets struct {
	dispatch    *persistence.InvocationDispatchTarget
	publication *persistence.DevelopmentPublicationInput
}

func loadAPIGovernedTargets(lookup func(string) (string, bool)) (apiGovernedTargets, error) {
	dispatch, err := loadGovernedDispatchTarget(lookup)
	if err != nil {
		return apiGovernedTargets{}, err
	}
	publication, err := loadGovernedPublicationTarget(lookup)
	if err != nil {
		return apiGovernedTargets{}, err
	}
	if publication != nil && dispatch != nil {
		return apiGovernedTargets{}, errors.New("select publication or invocation dispatch configuration")
	}
	return apiGovernedTargets{dispatch: dispatch, publication: publication}, nil
}

func assembleAPIRuntime(ctx context.Context, address string) (*apiRuntime, error) {
	if ctx == nil {
		return nil, errors.New("API startup context is required")
	}
	artifactContent, err := loadArtifactContentConfiguration(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	targets, err := loadAPIGovernedTargets(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	selection, err := selectAPIStartup(address, os.LookupEnv)
	if err != nil {
		return nil, err
	}
	if selection.oidc != nil {
		return assembleOIDCRuntime(ctx, selection, targets)
	}

	authenticator, authorizer, err := developmentSecurity(address)
	if err != nil {
		return nil, fmt.Errorf("development security configuration: %w", err)
	}
	if selection.databaseURL == "" {
		if targets.dispatch != nil || targets.publication != nil {
			return nil, errors.New("governed dispatch requires durable API mode")
		}
		if address != defaultAddress {
			return nil, errors.New("process-local reference mode may only bind to the default loopback address")
		}
		handler, err := api.NewHandler(authenticator, authorizer)
		if err != nil {
			return nil, fmt.Errorf("API authentication assembly: %w", err)
		}
		return &apiRuntime{handler: handler, mode: "reference"}, nil
	}

	database, err := openDurableRepository(ctx, selection.databaseURL)
	if err != nil {
		return nil, err
	}
	return database.compose(func(repository *persistence.Repository) (*apiRuntime, error) {
		return assembleDevelopmentDatabaseHandler(ctx, repository, authenticator, authorizer, targets, artifactContent)
	})
}

func assembleOIDCRuntime(ctx context.Context, selection apiStartupSelection, targets apiGovernedTargets) (*apiRuntime, error) {
	files := selection.oidc
	configuration, policy, err := loadOIDCSecurityConfiguration(
		files.configuration, files.certification, files.trustProfile,
	)
	if err != nil {
		return nil, err
	}
	defer clear(policy)
	database, err := openDurableRepository(ctx, selection.databaseURL)
	if err != nil {
		return nil, err
	}
	return database.compose(func(repository *persistence.Repository) (*apiRuntime, error) {
		assembly, err := composeOIDCSecurity(ctx, repository, configuration, policy, targets.dispatch, targets.publication)
		if err != nil {
			return nil, err
		}
		mode := "oidc-dpop"
		if targets.dispatch != nil {
			mode = "oidc-dpop-governed-development"
		}
		if targets.publication != nil {
			mode = "oidc-dpop-publishing-development"
		}
		return &apiRuntime{
			handler: assembly.Handler(), securityLifecycle: assembly.RunOIDCKeysetRefresh, mode: mode,
		}, nil
	})
}

func assembleDevelopmentDatabaseHandler(
	ctx context.Context,
	repository *persistence.Repository,
	authenticator authn.Authenticator,
	authorizer authz.Authorizer,
	targets apiGovernedTargets,
	artifactContent []api.DurableArtifactContentConfig,
) (*apiRuntime, error) {
	auditedAuthenticator, err := authn.NewAuditedAuthenticator(authenticator, repository)
	if err != nil {
		return nil, fmt.Errorf("durable authentication audit assembly: %w", err)
	}
	auditedAuthorizer, err := authz.NewAuditedAuthorizer(authorizer, repository)
	if err != nil {
		return nil, fmt.Errorf("durable authorization audit assembly: %w", err)
	}
	var handler http.Handler
	var mode string
	switch {
	case targets.publication != nil:
		mode = "durable-publishing-development"
		handler, err = api.NewPublishingDurableHandler(ctx, repository, auditedAuthenticator, auditedAuthorizer, *targets.publication, artifactContent...)
	case targets.dispatch != nil:
		mode = "durable-governed-development"
		handler, err = api.NewGovernedDurableHandler(ctx, repository, auditedAuthenticator, auditedAuthorizer, *targets.dispatch, artifactContent...)
	default:
		mode = "durable-development"
		handler, err = api.NewDurableHandler(repository, auditedAuthenticator, auditedAuthorizer, artifactContent...)
	}
	if err != nil {
		return nil, fmt.Errorf("durable API security assembly: %w", err)
	}
	return &apiRuntime{handler: handler, mode: mode}, nil
}

type apiDatabase struct {
	repository *persistence.Repository
	close      func()
}

// Ownership transfers to the runtime only after its complete handler is built.
func (database apiDatabase) compose(assemble func(*persistence.Repository) (*apiRuntime, error)) (*apiRuntime, error) {
	runtime, err := assemble(database.repository)
	if err != nil {
		database.close()
		return nil, err
	}
	runtime.closeDatabase = database.close
	return runtime, nil
}

func openDurableRepository(ctx context.Context, databaseURL string) (apiDatabase, error) {
	startupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	database, err := persistence.OpenSQL(startupCtx, databaseURL)
	if err == nil {
		err = persistence.RequireCurrentSchema(startupCtx, database)
		closeErr := database.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return apiDatabase{}, fmt.Errorf("durable API startup: %w", err)
	}
	pool, err := persistence.OpenPool(startupCtx, databaseURL)
	if err != nil {
		return apiDatabase{}, fmt.Errorf("durable API startup: %w", err)
	}
	return apiDatabase{repository: persistence.NewRepository(pool), close: pool.Close}, nil
}

func (runtime *apiRuntime) Close() {
	if runtime != nil && runtime.closeDatabase != nil {
		runtime.closeDatabase()
		runtime.closeDatabase = nil
	}
}

func developmentSecurity(address string) (authn.Authenticator, authz.Authorizer, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, nil, fmt.Errorf("parse HTTP address: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, nil, errors.New("development security requires an explicit loopback IP address")
	}

	token, exists := os.LookupEnv("DATAGROUND_DEVELOPMENT_BEARER_TOKEN")
	if !exists {
		return nil, nil, errors.New("DATAGROUND_DEVELOPMENT_BEARER_TOKEN is required")
	}
	if err := os.Unsetenv("DATAGROUND_DEVELOPMENT_BEARER_TOKEN"); err != nil {
		return nil, nil, fmt.Errorf("remove development bearer token from environment: %w", err)
	}
	principalID := os.Getenv("DATAGROUND_DEVELOPMENT_PRINCIPAL_ID")
	domainID := os.Getenv("DATAGROUND_DEVELOPMENT_ISOLATION_DOMAIN_ID")
	authorizer, err := authz.NewDevelopmentCedarAuthorizer(principalID, domainID)
	if err != nil {
		return nil, nil, fmt.Errorf("development Cedar authorization: %w", err)
	}
	authenticator, err := authn.NewDevelopmentAuthenticator(authn.DevelopmentConfig{
		BearerToken:       []byte(token),
		PrincipalID:       principalID,
		IsolationDomainID: domainID,
	})
	if err != nil {
		return nil, nil, err
	}
	return authenticator, authorizer, nil
}
