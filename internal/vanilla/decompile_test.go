package vanilla

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestVineflowerDecompileBuildsCommand asserts the default decompiler builds a
// Vineflower command line without spawning a JVM.
func TestVineflowerDecompileBuildsCommand(t *testing.T) {
	var (
		gotName string
		gotArgs []string
		called  bool
	)
	v := &Vineflower{
		JarPath: "/opt/vineflower.jar",
		Args:    []string{"--folder"},
		Runner: func(ctx context.Context, name string, args ...string) error {
			called = true
			gotName = name
			gotArgs = args
			return nil
		},
	}

	if err := v.Decompile(context.Background(), "/cache/local-src/1.21.4/server.jar", "/cache/local-src/1.21.4/src"); err != nil {
		t.Fatalf("Decompile() = %v", err)
	}
	if !called {
		t.Fatal("the injected runner was not called")
	}
	if gotName != "java" {
		t.Fatalf("command = %q, want java", gotName)
	}
	joined := strings.Join(gotArgs, " ")
	for _, want := range []string{
		"-jar /opt/vineflower.jar",
		"--folder",
		"/cache/local-src/1.21.4/server.jar /cache/local-src/1.21.4/src",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("arguments %q do not contain %q", joined, want)
		}
	}
	if gotArgs[len(gotArgs)-2] != "/cache/local-src/1.21.4/server.jar" {
		t.Fatalf("input jar = %q", gotArgs[len(gotArgs)-2])
	}
	if gotArgs[len(gotArgs)-1] != "/cache/local-src/1.21.4/src" {
		t.Fatalf("output directory = %q", gotArgs[len(gotArgs)-1])
	}
}

// TestVineflowerHonoursCustomJavaBinary asserts a non default JVM binary is
// passed through.
func TestVineflowerHonoursCustomJavaBinary(t *testing.T) {
	var gotName string
	v := &Vineflower{
		Java:    "/opt/jdk21/bin/java",
		JarPath: "/opt/vineflower.jar",
		Runner: func(ctx context.Context, name string, args ...string) error {
			gotName = name
			return nil
		},
	}
	if err := v.Decompile(context.Background(), "server.jar", "out"); err != nil {
		t.Fatalf("Decompile() = %v", err)
	}
	if gotName != "/opt/jdk21/bin/java" {
		t.Fatalf("command = %q", gotName)
	}
}

// TestVineflowerReportsRunnerFailure asserts a failing decompilation surfaces
// the runner error.
func TestVineflowerReportsRunnerFailure(t *testing.T) {
	sentinel := errors.New("jvm exploded")
	v := &Vineflower{
		JarPath: "/opt/vineflower.jar",
		Runner: func(ctx context.Context, name string, args ...string) error {
			return sentinel
		},
	}
	if err := v.Decompile(context.Background(), "server.jar", "out"); !errors.Is(err, sentinel) {
		t.Fatalf("Decompile() = %v, want the runner error", err)
	}
}

// TestVineflowerValidatesItsInputs asserts a missing jar, input or output is
// refused before any process is started.
func TestVineflowerValidatesItsInputs(t *testing.T) {
	runner := func(ctx context.Context, name string, args ...string) error {
		t.Fatal("the runner must not be called")
		return nil
	}
	var nilDecompiler *Vineflower
	if err := nilDecompiler.Decompile(context.Background(), "server.jar", "out"); !errors.Is(err, ErrMissingDecompiler) {
		t.Fatalf("nil decompiler = %v, want ErrMissingDecompiler", err)
	}
	if err := (&Vineflower{Runner: runner}).Decompile(context.Background(), "server.jar", "out"); !errors.Is(err, ErrMissingDecompiler) {
		t.Fatalf("missing jar path = %v, want ErrMissingDecompiler", err)
	}
	v := &Vineflower{JarPath: "/opt/vineflower.jar", Runner: runner}
	if err := v.Decompile(context.Background(), "", "out"); err == nil {
		t.Fatal("missing input jar = nil error")
	}
	if err := v.Decompile(context.Background(), "server.jar", ""); err == nil {
		t.Fatal("missing output directory = nil error")
	}
}

// TestNewVineflowerReadsEnvironment asserts the jar path can come from the
// environment, and that a missing one is an explicit error.
func TestNewVineflowerReadsEnvironment(t *testing.T) {
	t.Setenv(EnvVineflowerJar, "")
	if _, err := NewVineflower(""); !errors.Is(err, ErrMissingDecompiler) {
		t.Fatalf("NewVineflower() without a jar = %v, want ErrMissingDecompiler", err)
	}
	t.Setenv(EnvVineflowerJar, "/opt/vineflower.jar")
	v, err := NewVineflower("")
	if err != nil {
		t.Fatalf("NewVineflower() = %v", err)
	}
	if v.JarPath != "/opt/vineflower.jar" {
		t.Fatalf("jar path = %q", v.JarPath)
	}
	explicit, err := NewVineflower("/custom/vineflower.jar")
	if err != nil {
		t.Fatalf("NewVineflower(explicit) = %v", err)
	}
	if explicit.JarPath != "/custom/vineflower.jar" {
		t.Fatalf("jar path = %q", explicit.JarPath)
	}
}

// TestExecRunnerReportsFailures asserts the default runner wraps a missing
// binary and a failing command with a useful message.
func TestExecRunnerReportsFailures(t *testing.T) {
	err := ExecRunner(context.Background(), "definitely-not-a-real-binary-for-tests")
	if err == nil {
		t.Fatal("ExecRunner(missing binary) = nil error")
	}
	err = ExecRunner(context.Background(), "sh", "-c", "echo boom >&2; exit 3")
	if err == nil {
		t.Fatal("ExecRunner(failing command) = nil error")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("ExecRunner() = %v, want the command output", err)
	}
	if err := ExecRunner(context.Background(), "sh", "-c", "exit 0"); err != nil {
		t.Fatalf("ExecRunner(success) = %v", err)
	}
}
