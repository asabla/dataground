package main

import (
	"bytes"
	"io"
	"os"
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
