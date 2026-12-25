package vanilla

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// EnvVineflowerJar names the environment variable that points at the
// Vineflower jar used by the default decompiler.
const EnvVineflowerJar = "MC_SPEC_VINEFLOWER_JAR"

// ErrMissingDecompiler is returned when no decompiler could be configured.
var ErrMissingDecompiler = errors.New("vanilla: no decompiler configured")

// Runner executes an external command. It is injectable so unit tests never
// spawn a real JVM.
type Runner func(ctx context.Context, name string, args ...string) error

// ExecRunner runs a command through os/exec and reports its combined output in
// the error, so a failing decompilation is diagnosable.
func ExecRunner(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		trimmed := strings.TrimSpace(string(output))
		if trimmed == "" {
			return fmt.Errorf("vanilla: %s %s: %w", name, strings.Join(args, " "), err)
		}
		return fmt.Errorf("vanilla: %s %s: %w: %s", name, strings.Join(args, " "), err, trimmed)
	}
	return nil
}

// Decompiler turns a server jar into Java source files below outDir.
type Decompiler interface {
	Decompile(ctx context.Context, jarPath, outDir string) error
}

// Vineflower is the default Decompiler: it runs the Vineflower jar on a JVM.
type Vineflower struct {
	// Java is the java binary. "java" is used when it is empty.
	Java string
	// JarPath is the Vineflower jar.
	JarPath string
	// Args are extra arguments placed before the input jar.
	Args []string
	// Runner executes the command. ExecRunner is used when it is nil.
	Runner Runner
}

// NewVineflower returns a Vineflower decompiler for jarPath. An empty jarPath
// falls back to the MC_SPEC_VINEFLOWER_JAR environment variable.
func NewVineflower(jarPath string) (*Vineflower, error) {
	if strings.TrimSpace(jarPath) == "" {
		jarPath = os.Getenv(EnvVineflowerJar)
	}
	if strings.TrimSpace(jarPath) == "" {
		return nil, fmt.Errorf("%w: set %s to the Vineflower jar", ErrMissingDecompiler, EnvVineflowerJar)
	}
	return &Vineflower{JarPath: jarPath}, nil
}

// Decompile runs Vineflower on jarPath and writes the sources to outDir.
func (v *Vineflower) Decompile(ctx context.Context, jarPath, outDir string) error {
	if v == nil {
		return ErrMissingDecompiler
	}
	if strings.TrimSpace(v.JarPath) == "" {
		return fmt.Errorf("%w: vineflower jar path is required", ErrMissingDecompiler)
	}
	if strings.TrimSpace(jarPath) == "" {
		return errors.New("vanilla: decompile needs an input jar")
	}
	if strings.TrimSpace(outDir) == "" {
		return errors.New("vanilla: decompile needs an output directory")
	}

	java := v.Java
	if strings.TrimSpace(java) == "" {
		java = "java"
	}
	args := make([]string, 0, 8+len(v.Args))
	args = append(args, "-jar", v.JarPath, "-dgs=1", "-log=WARN")
	args = append(args, v.Args...)
	args = append(args, jarPath, outDir)

	runner := v.Runner
	if runner == nil {
		runner = ExecRunner
	}
	return runner(ctx, java, args...)
}
