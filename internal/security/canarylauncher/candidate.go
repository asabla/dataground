package canarylauncher

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"regexp"
	"time"

	"github.com/asabla/dataground/internal/execution/openshell"
)

var candidateImagePattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// CheckCandidate runs the complete synthetic credential scan against one exact
// experimental image. It returns no serializable certification record and never
// acquires real provider credentials.
func CheckCandidate(ctx context.Context, config Config, image string) error {
	if config.supervisorCandidateImage != "" {
		return ErrInvalidConfiguration
	}
	return checkCandidate(ctx, config, image)
}

// CheckSupervisorCandidate scans the explicit image pair under the checked
// strict Rosetta policy. It acquires only synthetic credentials, returns no
// serializable evidence, and cannot be used as stock-profile certification.
func CheckSupervisorCandidate(ctx context.Context, config Config, image, supervisor string) error {
	if !candidateImagePattern.MatchString(supervisor) || config.supervisorCandidateImage != "" {
		return ErrInvalidConfiguration
	}
	config.supervisorCandidateImage = supervisor
	return checkCandidate(ctx, config, image)
}

func checkCandidate(ctx context.Context, config Config, image string) error {
	if ctx == nil || !candidateImagePattern.MatchString(image) {
		return ErrInvalidConfiguration
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Minute)
	defer stop()
	if err := inspectCandidate(ctx, config, image); err != nil {
		return err
	}
	_, err := run(ctx, config, image)
	return err
}

func inspectCandidate(ctx context.Context, config Config, image string) error {
	resolved, err := resolveConfig(config)
	if err != nil {
		return err
	}
	inspectionCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(inspectionCtx, resolved.dockerBinary, "image", "inspect", image,
		"--format", `{"id":{{json .Id}},"user":{{json .Config.User}},"labels":{{json .Config.Labels}}}`)
	cmd.Env = dockerClientEnvironment()
	cmd.WaitDelay = time.Second
	var output candidateInspectionOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil || !validCandidateInspection(output.buffer.Bytes(), image) {
		return ErrInvalidConfiguration
	}
	if config.supervisorCandidateImage != "" {
		cmd := exec.CommandContext(inspectionCtx, resolved.dockerBinary, "image", "inspect", config.supervisorCandidateImage, "--format", openshell.SupervisorCandidateInspectionFormat)
		cmd.Env, cmd.WaitDelay = dockerClientEnvironment(), time.Second
		var supervisorOutput candidateInspectionOutput
		cmd.Stdout = &supervisorOutput
		if cmd.Run() != nil || !openshell.VerifySupervisorCandidateInspection(supervisorOutput.buffer.Bytes(), config.supervisorCandidateImage) {
			return ErrInvalidConfiguration
		}
	}
	return nil
}

func validCandidateInspection(data []byte, image string) bool {
	var inspection struct {
		ID     string            `json:"id"`
		User   string            `json:"user"`
		Labels map[string]string `json:"labels"`
	}
	return candidateImagePattern.MatchString(image) && json.Unmarshal(data, &inspection) == nil &&
		inspection.ID == image && inspection.User == "sandbox" &&
		inspection.Labels["dataground.dev.codex-compatibility-source"] == "4c70bff480af37b1bf1a9b352b8341060fe55755" &&
		inspection.Labels["dataground.dev.certification-eligible"] == "false"
}

type candidateInspectionOutput struct{ buffer bytes.Buffer }

func (output *candidateInspectionOutput) Write(data []byte) (int, error) {
	if output.buffer.Len()+len(data) > 16<<10 {
		return 0, io.ErrShortBuffer
	}
	return output.buffer.Write(data)
}
