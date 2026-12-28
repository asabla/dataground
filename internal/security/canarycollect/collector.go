package canarycollect

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/asabla/dataground/internal/security/canaryscan"
)

var (
	ErrInvalidConfiguration = errors.New("invalid credential source collection configuration")
	ErrAcquisition          = errors.New("credential source acquisition failed")
	ErrScan                 = errors.New("credential source scan failed")
	ErrScanInputLimit       = errors.New("credential source scan input limit exceeded")
	ErrCanaryDetected       = errors.New("credential canary detected")
	ErrSourceClose          = errors.New("credential source close failed")
	ErrCollectionIncomplete = errors.New("credential source collection is incomplete")
)

type sourceFailure struct {
	surface string
}

func (failure *sourceFailure) Error() string {
	return ErrAcquisition.Error()
}

func FailureSurfaceOf(err error) string {
	var failure *sourceFailure
	if errors.As(err, &failure) {
		return failure.surface
	}
	return ""
}

func sourceError(surface string, err error) error {
	return errors.Join(err, &sourceFailure{surface: surface})
}

var surfaceLimits = map[string]int64{
	"sandbox-process":     16 << 20,
	"sandbox-environment": 16 << 20,
	"sandbox-filesystem":  256 << 20,
	"provider-arguments":  16 << 20,
	"gateway-logs":        256 << 20,
	"sandbox-logs":        256 << 20,
	"runtime-errors":      16 << 20,
}

var surfaceOrder = []string{
	"sandbox-process",
	"sandbox-environment",
	"sandbox-filesystem",
	"provider-arguments",
	"gateway-logs",
	"sandbox-logs",
	"runtime-errors",
}

type ResourceNames struct {
	Gateway  string
	Sandbox  string
	Provider string
	Runtime  string
}

type SourceRequest struct {
	RunID        string
	Surface      string
	ResourceName string
}

type Source struct {
	Surface string
	Acquire func(context.Context, SourceRequest) (io.ReadCloser, error)
}

type Config struct {
	RunID            string
	CanaryCommitment string
	Resources        ResourceNames
	Sources          []Source
}

// ValidateConfig checks the complete collector plan without acquiring a source.
func ValidateConfig(config Config) error {
	_, err := validate(config)
	return err
}

// Collection is an opaque ordered set of scanner-owned reports. Its JSON form
// is the checks array consumed by the credential evidence contract.
type Collection struct {
	reports  []canaryscan.Report
	complete bool
}

// Collect validates the complete seven-source plan before acquisition, then
// opens each source once in canonical order and passes it directly to the
// scanner-owned report boundary.
func Collect(ctx context.Context, config Config) (Collection, error) {
	plans, err := validate(config)
	if err != nil {
		return Collection{}, err
	}

	collection := Collection{reports: make([]canaryscan.Report, 0, len(plans))}
	for _, plan := range plans {
		if err := ctx.Err(); err != nil {
			return collection, sourceError(plan.report.Surface, errors.Join(ErrAcquisition, err))
		}
		source, acquireErr := plan.acquire(ctx, plan.request)
		if acquireErr != nil {
			outcome := error(ErrAcquisition)
			if source != nil {
				if closeErr := source.Close(); closeErr != nil {
					outcome = errors.Join(outcome, ErrSourceClose)
				}
			}
			return collection, collectionError(sourceError(plan.report.Surface, outcome), ctx)
		}
		if source == nil {
			return collection, collectionError(sourceError(plan.report.Surface, ErrAcquisition), ctx)
		}

		report, scanErr := canaryscan.ScanReport(ctx, source, plan.report)
		closeErr := source.Close()
		collection.reports = append(collection.reports, report)

		var outcome error
		switch {
		case scanErr != nil:
			outcome = scanFailure(scanErr)
		case report.HasMatches():
			outcome = ErrCanaryDetected
		}
		if closeErr != nil {
			outcome = errors.Join(outcome, ErrSourceClose)
		}
		if outcome != nil {
			return collection, collectionError(sourceError(plan.report.Surface, outcome), ctx)
		}
	}
	collection.complete = true
	return collection, nil
}

func scanFailure(err error) error {
	if errors.Is(err, canaryscan.ErrInputLimit) {
		return errors.Join(ErrScan, ErrScanInputLimit)
	}
	return ErrScan
}

// RequireSamples applies the stricter qualification coverage rule after
// collection, preserving the historical evidence contract for empty streams.
func (collection Collection) RequireSamples() error {
	if !collection.complete || len(collection.reports) != len(surfaceOrder) {
		return ErrCollectionIncomplete
	}
	for i, report := range collection.reports {
		if !report.InspectedInput() {
			return sourceError(surfaceOrder[i], ErrCollectionIncomplete)
		}
	}
	return nil
}

func (collection Collection) MarshalJSON() ([]byte, error) {
	if !collection.complete {
		return nil, ErrCollectionIncomplete
	}
	return json.Marshal(collection.reports)
}

type sourcePlan struct {
	acquire func(context.Context, SourceRequest) (io.ReadCloser, error)
	request SourceRequest
	report  canaryscan.ReportConfig
}

func validate(config Config) ([]sourcePlan, error) {
	if len(config.Sources) != len(surfaceOrder) {
		return nil, ErrInvalidConfiguration
	}

	sources := make(
		map[string]func(context.Context, SourceRequest) (io.ReadCloser, error),
		len(config.Sources),
	)
	for _, source := range config.Sources {
		if source.Acquire == nil {
			return nil, ErrInvalidConfiguration
		}
		if _, exists := sources[source.Surface]; exists {
			return nil, ErrInvalidConfiguration
		}
		sources[source.Surface] = source.Acquire
	}

	plans := make([]sourcePlan, 0, len(surfaceOrder))
	for _, surface := range surfaceOrder {
		acquire, ok := sources[surface]
		if !ok {
			return nil, ErrInvalidConfiguration
		}
		resource := resourceName(config.Resources, surface)
		report := canaryscan.ReportConfig{
			Surface:          surface,
			RunID:            config.RunID,
			ResourceName:     resource,
			CanaryCommitment: config.CanaryCommitment,
			MaxBytes:         surfaceLimits[surface],
		}
		if err := canaryscan.ValidateReportConfig(report); err != nil {
			return nil, ErrInvalidConfiguration
		}
		plans = append(plans, sourcePlan{
			acquire: acquire,
			request: SourceRequest{
				RunID:        config.RunID,
				Surface:      surface,
				ResourceName: resource,
			},
			report: report,
		})
	}
	return plans, nil
}

func resourceName(resources ResourceNames, surface string) string {
	switch surface {
	case "gateway-logs":
		return resources.Gateway
	case "provider-arguments":
		return resources.Provider
	case "runtime-errors":
		return resources.Runtime
	default:
		return resources.Sandbox
	}
}

func collectionError(outcome error, ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(outcome, err)
	}
	return outcome
}
