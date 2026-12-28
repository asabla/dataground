package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/asabla/dataground/internal/security/canarylauncher"
)

func main() {
	var config canarylauncher.Config
	var qualify12, qualify14 bool
	var tools string
	flag.StringVar(&config.RepositoryRoot, "repository-root", ".", "repository root containing the checked OpenShell profile")
	flag.StringVar(&config.WorkspaceRoot, "workspace-root", "", "pre-existing owner-only mode-0700 verifier workspace root")
	flag.StringVar(&config.OpenShellBinary, "openshell-binary", "openshell", "OpenShell CLI executable")
	flag.StringVar(&config.DockerBinary, "docker-binary", "docker", "Docker CLI executable")
	flag.BoolVar(&qualify12, "qualify-0.1.12", false, "run the separately pinned synthetic 0.1.12 qualification")
	flag.BoolVar(&qualify14, "qualify-0.1.14", false, "run the separately pinned synthetic 0.1.14 qualification")
	flag.StringVar(&tools, "qualification-tools", "", "directory of pinned 0.1.14 Docker driver and sandbox executables")
	flag.Parse()
	if flag.NArg() != 0 || config.WorkspaceRoot == "" || (qualify12 && qualify14) || qualify14 != (tools != "") {
		fail(canarylauncher.FailureStageConfiguration)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if qualify12 || qualify14 {
		version := "0.1.12"
		if qualify14 {
			version = "0.1.14"
		}
		result, err := canarylauncher.RunQualification(ctx, config, version, tools)
		writeResult(result, err)
		return
	}
	result, err := canarylauncher.Run(ctx, config)
	writeResult(result, err)
}

func writeResult(result json.Marshaler, err error) {
	if err != nil {
		fail(canarylauncher.StageOf(err))
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(true)
	if err := encoder.Encode(result); err != nil {
		fail(canarylauncher.FailureStageSerialization)
	}
}

func fail(stage canarylauncher.FailureStage) {
	_, _ = fmt.Fprintf(os.Stderr, "credential evidence run failed at %s stage\n", stage)
	os.Exit(1)
}
