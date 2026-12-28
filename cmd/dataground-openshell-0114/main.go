// Command dataground-openshell-0114 collects private evidence for one exact
// published workspace candidate. It never issues a runtime acceptance.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"syscall"
	"time"

	"github.com/asabla/dataground/internal/execution/runtimeevidence"
	"github.com/asabla/dataground/internal/security/canarylauncher"
)

type publication struct {
	Digest       string `json:"digest"`
	Source       string `json:"sourceCommit"`
	Run          string `json:"runId"`
	Attempt      string `json:"runAttempt"`
	Architecture string `json:"architecture"`
}

type diagnosticOptions struct {
	enabled     bool
	model       string
	credentials string
}

func (d diagnosticOptions) valid() bool {
	if !d.enabled {
		return d.model == "" && d.credentials == ""
	}
	return os.Getenv("CI") == "" && os.Getenv("GITHUB_ACTIONS") == "" && filepath.IsAbs(d.credentials) && filepath.Clean(d.credentials) == d.credentials && regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$").MatchString(d.model)
}

type request struct {
	Diagnostic  *runtimeevidence.LocalDiagnosticResult `json:"diagnostic,omitempty"`
	Model       string                                 `json:"model,omitempty"`
	Publication publication                            `json:"publication"`
	Directory   string                                 `json:"directory"`
	TrustedRoot string                                 `json:"trustedRootSHA256"`
	ImageID     string                                 `json:"imageId,omitempty"`
	Observation *canarylauncher.CandidateScan          `json:"observation,omitempty"`
}

var errCollect = errors.New("0.1.14 evidence collection failed")
var imageID = regexp.MustCompile("^sha256:[a-f0-9]{64}$")

func main() {
	var input request
	var diagnostic diagnosticOptions
	flag.BoolVar(&diagnostic.enabled, "local-diagnostic", false, "after scanning, run billable local model cases and consume the supplied private bundle")
	flag.StringVar(&diagnostic.model, "model", "", "explicit local diagnostic model")
	flag.StringVar(&diagnostic.credentials, "credential-directory", "", "fresh private access_token and account_id directory")
	var config canarylauncher.Config
	var tools string
	config.RepositoryRoot = "."
	input.Publication.Architecture = "amd64"
	flag.StringVar(&input.Publication.Digest, "digest", "", "published Codex manifest digest")
	flag.StringVar(&input.Publication.Source, "source-commit", "", "clean checked out publication commit")
	flag.StringVar(&input.Publication.Run, "run-id", "", "publication workflow run")
	flag.StringVar(&input.Publication.Attempt, "run-attempt", "", "publication workflow attempt")
	flag.StringVar(&input.Directory, "evidence-directory", "", "absolute owner-only directory with private proof files")
	flag.StringVar(&input.TrustedRoot, "trusted-root-sha256", "", "independent Sigstore root pin")
	flag.StringVar(&config.WorkspaceRoot, "workspace-root", "", "separate owner-only scratch directory")
	flag.StringVar(&config.OpenShellBinary, "openshell-binary", "openshell", "pinned release CLI")
	flag.StringVar(&tools, "qualification-tools", "", "pinned release libexec directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if flag.NArg() != 0 || collect(ctx, input, config, tools, diagnostic) != nil {
		fmt.Fprintln(os.Stderr, errCollect)
		os.Exit(1)
	}
}

func collect(ctx context.Context, input request, config canarylauncher.Config, tools string, diagnostic diagnosticOptions) error {
	if !diagnostic.valid() || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || tools == "" || config.WorkspaceRoot == "" || !filepath.IsAbs(input.Directory) || filepath.Clean(input.Directory) != input.Directory {
		return errCollect
	}
	info, err := os.Lstat(input.Directory)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return errCollect
	}
	root, err := os.OpenRoot(input.Directory)
	if err != nil {
		return errCollect
	}
	defer root.Close()
	if _, err := root.Lstat("credential-scan.json"); !errors.Is(err, os.ErrNotExist) {
		return errCollect
	}
	if diagnostic.enabled {
		if _, err := root.Lstat("diagnostic.json"); !errors.Is(err, os.ErrNotExist) {
			return errCollect
		}
	}
	id, err := verify(ctx, input)
	if err != nil || !imageID.Match(id) {
		return errCollect
	}
	input.ImageID = string(id)
	scan, err := canarylauncher.ScanCandidate(ctx, config, tools, input.ImageID)
	if err != nil {
		return errCollect
	}
	input.Observation = &scan
	data, err := verify(ctx, input)
	if err != nil || ctx.Err() != nil {
		return errCollect
	}
	if err := store(root, "credential-scan.json", data); err != nil || !diagnostic.enabled {
		return err
	}
	result, err := runtimeevidence.LaunchReleaseDiagnostic(ctx, runtimeevidence.ReleaseDiagnosticConfig{
		Launcher: config, Tools: tools, Model: diagnostic.model, CredentialDirectory: diagnostic.credentials,
		SourceCommit: input.Publication.Source, Scan: scan, ScanSHA256: fmt.Sprintf("%x", sha256.Sum256(data)),
	})
	if err != nil {
		return errCollect
	}
	input.Diagnostic = &result
	input.Model = diagnostic.model
	verified, err := verify(ctx, input)
	if err != nil || ctx.Err() != nil {
		return errCollect
	}
	return store(root, "diagnostic.json", verified)
}

// The helper verifies the signed raw configuration and the exact completed
// attempt both before acquisition and before binding the local observation.
func verify(ctx context.Context, input request) ([]byte, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, errCollect
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "scripts/openshell-0114-collect.mjs")
	cmd.Stdin = bytes.NewReader(data)
	var output boundedOutput
	cmd.Stdout = &output
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil || ctx.Err() != nil {
		return nil, errCollect
	}
	return output.buffer.Bytes(), nil
}

type boundedOutput struct{ buffer bytes.Buffer }

func (out *boundedOutput) Write(p []byte) (int, error) {
	if len(p)+out.buffer.Len() > 64<<10 {
		return 0, io.ErrShortBuffer
	}
	return out.buffer.Write(p)
}

func store(root *os.Root, name string, data []byte) error {
	if !json.Valid(data) || len(data) > 64<<10 {
		return errCollect
	}
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errCollect
	}
	_, err = file.Write(data)
	if errors.Join(err, file.Close()) != nil {
		_ = root.Remove(name)
		return errCollect
	}
	return nil
}
