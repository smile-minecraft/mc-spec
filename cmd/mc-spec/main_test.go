package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cli"
)

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"version"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
	if !strings.Contains(stdout.String(), "mc-spec") {
		t.Fatalf("expected version output to contain the binary name, got %q", stdout.String())
	}
}

func TestRunDefaultHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
	if !strings.Contains(stdout.String(), "Usage:") {
		t.Fatalf("expected the usage text, got %q", stdout.String())
	}
	for _, command := range []string{"sync", "index-vanilla", "packet", "registry", "api", "wiki", "constraints", "diff-version", "vanilla", "mcp"} {
		if !strings.Contains(stdout.String(), command) {
			t.Fatalf("expected the usage text to document %q", command)
		}
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"nope"}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected a non-zero exit code for an unknown command")
	}
	if !strings.Contains(stderr.String(), "unknown command") {
		t.Fatalf("expected an unknown command message, got %q", stderr.String())
	}
}
