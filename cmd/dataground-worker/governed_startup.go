package main

import (
	"context"
	"errors"

	"github.com/asabla/dataground/internal/execution/openshell"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
	"github.com/jackc/pgx/v5/pgxpool"
)

type governedStartup struct {
	candidateImage    string
	model             string
	acceptanceProfile string
}

// Prepare readiness and acquire worker-owned resources before assembling drivers.
func (resources *workerResources) prepareGoverned(
	ctx context.Context,
	pool *pgxpool.Pool,
	repository *persistence.Repository,
	config workerConfig,
) (governedStartup, error) {
	var checker runtimeCertificationReadiness
	var candidateImage, model, acceptanceProfile string
	var err error
	if config.localAcceptance != nil {
		if !config.localAcceptance.valid() {
			return governedStartup{}, ErrRuntimeCertificationUnavailable
		}
		resources.runtimeAcceptance = &localRuntimeAcceptanceChecker{config: *config.localAcceptance}
		checker = resources.runtimeAcceptance
		acceptanceProfile = config.localAcceptance.acceptanceProfile()
		candidateImage, model = config.localAcceptance.image, config.localAcceptance.model
	} else {
		checker, err = newRuntimeCertificationChecker(config.certification, nodeRuntimeCertificationVerifier{})
		if err != nil {
			return governedStartup{}, err
		}
	}
	if err := checker.Check(ctx); err != nil {
		return governedStartup{}, err
	}
	var runtimeProfile string
	if err := pool.QueryRow(ctx, `
		SELECT runtime_profile
		FROM service_revisions
		WHERE isolation_domain_id = $1
		  AND service_id = $2
		  AND id = $3
		  AND state = 'published'
	`, config.runtimeTarget().isolationDomainID, config.runtimeTarget().serviceID,
		config.runtimeTarget().revisionID).Scan(&runtimeProfile); err != nil ||
		runtimeProfile != reconcile.CodexAppServerRuntimeProfileV1 {
		return governedStartup{}, ErrRuntimeCertificationScopeMismatch
	}
	resources.interactionExpiry, err = newInteractionExpiryOwner(ctx, repository, config.isolationDomainID, interactionExpiryInterval, interactionExpiryTimeout)
	if err != nil {
		return governedStartup{}, err
	}
	resources.readiness = governedWorkerReadiness{certification: checker, interactions: resources.interactionExpiry}
	if err := resources.openWorkspaces(config); err != nil {
		return governedStartup{}, err
	}
	return governedStartup{candidateImage: candidateImage, model: model, acceptanceProfile: acceptanceProfile}, nil
}

func (resources *workerResources) openWorkspaces(config workerConfig) error {
	policyWorkspace, err := openshell.OpenPolicyWorkspace(config.policyWorkspace)
	if err != nil {
		return err
	}
	exportWorkspace, err := openshell.OpenExportWorkspace(config.exportWorkspace, config.maximumArtifactBytes)
	if err != nil {
		return errors.Join(err, policyWorkspace.Close())
	}
	resources.policyWorkspace = policyWorkspace
	resources.exportWorkspace = exportWorkspace
	return nil
}
