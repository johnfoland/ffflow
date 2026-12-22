package main

import (
	"bytes"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newRootCmd("v1.2.3")
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestVersionFlag(t *testing.T) {
	out, err := execute(t, "--version")
	if err != nil {
		t.Fatal(err)
	}
	if want := "ffflow version v1.2.3\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestUnknownCommandFails(t *testing.T) {
	out, err := execute(t, "nonsense")
	if err == nil {
		t.Fatal("expected an error for an unknown command")
	}
	if !strings.Contains(out, "nonsense") {
		t.Errorf("error output %q does not name the unknown command", out)
	}
}
