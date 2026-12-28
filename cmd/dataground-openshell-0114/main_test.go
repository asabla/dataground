package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPrivateEvidenceIsBoundedAndNeverReplaced(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "credential-scan.json"
	data := []byte("{\"test\":true}\n")
	if store(root, name, []byte("truncated")) == nil || store(root, name, data) != nil || store(root, name, []byte("{}")) == nil {
		t.Fatal("unsafe evidence write")
	}
	info, err := root.Stat(name)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("evidence permissions")
	}
	read, err := root.ReadFile(name)
	if err != nil || !bytes.Equal(data, read) {
		t.Fatal("evidence changed")
	}
	if err := root.Symlink(name, "link"); err != nil || store(root, "link", data) == nil {
		t.Fatal("followed symlink")
	}
	var output boundedOutput
	if _, err := io.Copy(&output, bytes.NewReader(make([]byte, 65537))); err == nil {
		t.Fatal("unbounded verifier output")
	}
}

func TestModelCasesRequireExplicitLocalOptIn(t *testing.T) {
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")
	for _, d := range []diagnosticOptions{{enabled: true}, {credentials: "/tmp/input", model: "model"}, {enabled: true, credentials: "relative", model: "model"}, {enabled: true, credentials: "/tmp/input"}} {
		if d.valid() {
			t.Fatal("incomplete diagnostic selection")
		}
	}
	d := diagnosticOptions{enabled: true, credentials: "/tmp/input", model: "model"}
	if !d.valid() {
		t.Fatal("local selection failed")
	}
	t.Setenv("CI", "true")
	if d.valid() || !(diagnosticOptions{}).valid() {
		t.Fatal("CI model gate")
	}
}

func TestCollectorSuppressesPrivateArguments(t *testing.T) {
	for _, args := range [][]string{{"--local-diagnostic=private-value"}, {"--private-value"}, {"private-value"}} {
		checkFailure(t, args, 2, "arguments")
	}
	checkFailure(t, []string{"--model", "private-value"}, 1, "configuration")

	var stderr bytes.Buffer
	if run(t.Context(), []string{"--help"}, &stderr) != 0 || !strings.Contains(stderr.String(), "-credential-directory") {
		t.Fatal("missing usage")
	}
}

func TestCollectorReportsOnlyTheFailedBoundary(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("collector requires linux/amd64")
	}
	dir := filepath.Join(t.TempDir(), "private-evidence")
	args := []string{"--workspace-root", "/private-scratch", "--qualification-tools", "/private-tools", "--evidence-directory", dir}
	checkFailure(t, args, 1, "evidence-directory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	node := filepath.Join(bin, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\necho private-output\necho private-error >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, args, 1, "publication-verification")
	if err := os.WriteFile(node, []byte("#!/bin/sh\nprintf sha256:"+strings.Repeat("a", 64)+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, args, 1, "credential-scan/configuration")
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")
	if err := os.WriteFile(filepath.Join(dir, "diagnostic.json"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, append(args, "--local-diagnostic", "--credential-directory", "/private-bundle", "--model", "private-model"), 1, "diagnostic-output-check")
	if err := os.WriteFile(filepath.Join(dir, "credential-scan.json"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, args, 1, "scan-output-check")
}

func checkFailure(t *testing.T, args []string, status int, stage string) {
	t.Helper()
	var stderr bytes.Buffer
	code := run(t.Context(), args, &stderr)
	if code != status || stderr.String() != "0.1.14 evidence collection failed at "+stage+"\n" {
		t.Fatalf("unexpected exit or output for %s (status %d)", stage, code)
	}
}
