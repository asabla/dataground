package canarylauncher

import (
	"bytes"
	"context"
	"os"
	"path/filepath"

	"github.com/asabla/dataground/internal/execution/openshell"
	"github.com/asabla/dataground/internal/security/canaryharness"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

// ReleaseGateway owns a second, independent 0.1.14 topology for the local
// runtime diagnostic. The synthetic scan has already destroyed its gateway.
type ReleaseGateway struct {
	config    resolvedConfig
	profile   canaryprofile.QualificationProfile
	workspace *topologyWorkspace
	host      *composeHost
	container string
	rendered  string
	gateway   string
}

func OpenReleaseGateway(config Config, tools, runID string) (*ReleaseGateway, error) {
	names, err := canaryharness.NamesForRun(runID)
	if err != nil || tools == "" || config.supervisorCandidateImage != "" || config.qualification != nil {
		return nil, ErrInvalidConfiguration
	}
	names.Provider = "dg-runtime-provider-" + runID
	resolved, err := resolveConfig(config)
	if err != nil {
		return nil, err
	}
	profile, _ := canaryprofile.Qualification(canaryprofile.Release0114)
	if err := verifyQualificationArchive(resolved.repositoryRoot, profile); err != nil {
		return nil, err
	}
	dir := filepath.Join(resolved.repositoryRoot, profile.Topology())
	compose, err := readVerifiedFile(filepath.Join(dir, "docker-compose.yml"), profile.ComposeSHA256)
	if err != nil {
		return nil, err
	}
	gateway, err := readVerifiedFile(filepath.Join(dir, "gateway.toml"), profile.GatewayConfigSHA256)
	if err != nil {
		return nil, err
	}
	rendered, err := renderQualificationGateway(gateway, runID)
	if err != nil {
		return nil, err
	}
	uid, gid, dockerGroup, err := dockerProcessIdentity()
	if err != nil {
		return nil, err
	}
	workspace, err := openTopologyWorkspace(resolved.workspaceRoot, runID, compose, rendered)
	if err != nil {
		return nil, err
	}
	resolved.openShellBinary, err = workspace.installQualificationTools(resolved.openShellBinary, tools, *profile.Tools)
	if err != nil {
		_ = workspace.Cleanup(context.Background())
		return nil, err
	}
	host, err := newComposeHost(runID, names, resolved.dockerBinary, workspace.ComposePath(), workspace.StatePath(), workspace.JWTPath(), uid, gid, dockerGroup, execCommandRunner{})
	if err != nil {
		_ = workspace.Cleanup(context.Background())
		return nil, err
	}
	host.gatewayImage, host.sandboxNamespace = profile.GatewayImage, names.Workspace
	return &ReleaseGateway{config: resolved, profile: profile, workspace: workspace, host: host, rendered: sha256Hex(rendered), gateway: names.Gateway}, nil
}

func renderQualificationGateway(template []byte, runID string) ([]byte, error) {
	token := []byte(canaryprofile.QualificationGatewayToken)
	if !runIDPattern.MatchString(runID) || bytes.Count(template, token) != 2 {
		return nil, ErrTopologyDrift
	}
	return bytes.ReplaceAll(template, token, []byte(runID)), nil
}

func (g *ReleaseGateway) Binary() string         { return g.config.openShellBinary }
func (g *ReleaseGateway) Name() string           { return g.gateway }
func (g *ReleaseGateway) RenderedSHA256() string { return g.rendered }

func (g *ReleaseGateway) Start(ctx context.Context) error {
	if !qualificationPortsAvailable() {
		return ErrLaunch
	}
	id, err := g.host.Start(ctx)
	if err != nil {
		return err
	}
	g.container = id
	home := filepath.Join(g.workspace.StatePath(), "cli-home")
	if err := os.Mkdir(home, 0700); err != nil {
		return ErrLaunch
	}
	runner := openshell.ExecRunner{Environment: []string{"HOME=" + home, "PATH=/usr/bin:/bin"}}
	if err := importQualificationProvider(ctx, g.config, g.workspace, runner, g.profile); err != nil {
		return err
	}
	return g.Check(ctx)
}

func (g *ReleaseGateway) Check(ctx context.Context) error {
	if !containerIDPattern.MatchString(g.container) {
		return ErrLaunch
	}
	for path, digest := range map[string]string{
		g.workspace.gatewayPath:   g.rendered,
		g.workspace.ComposePath(): g.profile.ComposeSHA256,
		g.Binary():                g.profile.Tools.CLI,
		filepath.Join(g.workspace.path, "tools/libexec/openshell-driver-docker"): g.profile.Tools.DockerDriver,
		filepath.Join(g.workspace.path, "tools/libexec/openshell-sandbox"):       g.profile.Tools.SandboxRuntime,
	} {
		if _, err := readVerifiedBytes(path, digest, 64<<20); err != nil {
			return err
		}
	}
	return g.host.checkContainer(ctx, g.container)
}

func (g *ReleaseGateway) Cleanup(ctx context.Context) error {
	if err := g.host.Stop(ctx); err != nil {
		return err
	}
	return g.workspace.Cleanup(ctx)
}
