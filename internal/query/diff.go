package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/diff"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// DiffQuery configures a version comparison between two core packs.
type DiffQuery struct {
	// FromVersion is the older Minecraft version.
	FromVersion string
	// ToVersion is the newer Minecraft version.
	ToVersion string
	// FromPath and ToPath override the pack paths resolved from the cache
	// manifest.
	FromPath string
	ToPath   string
	// Topics is a comma separated topic list: packets, registries, api. An
	// empty value compares every topic.
	Topics string
}

// DiffVersion compares two core packs of the local cache and returns the
// structural difference report. Both packs are opened read-only.
func (e *Engine) DiffVersion(ctx context.Context, q DiffQuery) (*diff.DiffReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fromVersion := strings.TrimSpace(q.FromVersion)
	toVersion := strings.TrimSpace(q.ToVersion)

	fromPath := strings.TrimSpace(q.FromPath)
	if fromPath == "" {
		if fromVersion == "" {
			return nil, fmt.Errorf("%w: --from version or path is required", ErrInvalidOption)
		}
		path, err := e.corePathForVersion(fromVersion)
		if err != nil {
			return nil, err
		}
		fromPath = path
	}
	toPath := strings.TrimSpace(q.ToPath)
	if toPath == "" {
		if toVersion == "" {
			toVersion = e.version
		}
		if toVersion == "" {
			return nil, fmt.Errorf("%w: --to version or path is required", ErrInvalidOption)
		}
		path, err := e.corePathForVersion(toVersion)
		if err != nil {
			return nil, err
		}
		toPath = path
	}

	topics, err := diff.ParseTopics(q.Topics)
	if err != nil {
		return nil, err
	}
	report, err := diff.Diff(ctx, diff.DiffOptions{
		FromPath: fromPath,
		ToPath:   toPath,
		Topics:   topics,
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}

// corePathForVersion resolves the core pack of one Minecraft version from
// the local manifest.
func (e *Engine) corePathForVersion(version string) (string, error) {
	if e.manifest == nil {
		return "", fmt.Errorf("%w: core %s (no local manifest; run \"mc-spec sync\")", ErrPackUnavailable, version)
	}
	for _, artifact := range e.manifest.Packs {
		if artifact.Kind != schema.PackCore {
			continue
		}
		if !strings.EqualFold(artifact.MinecraftVersion, version) {
			continue
		}
		if path, ok := e.resolveArtifact(artifact); ok {
			return path, nil
		}
	}
	return "", fmt.Errorf("%w: core %s (run \"mc-spec sync --version %s\")", ErrPackUnavailable, version, version)
}
