package tests

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/query"
)

// Latency targets of the offline query engine.
const (
	// queryBudget is the acceptance target of the project: one offline pack
	// query must stay below 10 ms at the 95th percentile.
	queryBudget = 10 * time.Millisecond
	// diffBudget is the budget of one cross-version comparison. It is looser
	// than queryBudget because every call opens two SQLite packs read-only and
	// compares three topics, so the pack open dominates the measurement.
	diffBudget = 250 * time.Millisecond
	// latencySamples is the number of timed lookups per surface. It is large
	// enough for a stable 95th percentile and small enough to keep the test
	// fast.
	latencySamples = 100
)

// offlineWorkload is one named offline lookup that the latency benchmark and
// the percentile test both measure.
type offlineWorkload struct {
	name string
	run  func(ctx context.Context) error
}

// p95 returns the 95th percentile of samples. The samples are copied first so
// the caller keeps its own ordering.
func p95(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	index := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

// openLatencyEngine opens a query engine over the fixture cache. The engine
// opens every pack lazily, so each workload is warmed up before it is timed.
func openLatencyEngine(tb testing.TB, fx *fixture) *query.Engine {
	tb.Helper()
	engine, err := query.Open(query.Options{Cache: fx.Cache, Version: fx.Version})
	if err != nil {
		tb.Fatalf("open query engine: %v", err)
	}
	tb.Cleanup(func() { _ = engine.Close() })
	return engine
}

// coreWorkloads covers the stage one core lookups: packets, registries and the
// curated constraint rules.
func coreWorkloads(engine *query.Engine, version string) []offlineWorkload {
	return []offlineWorkload{
		{
			name: "packet_lookup",
			run: func(ctx context.Context) error {
				result, err := engine.LookupPacket(ctx, query.PacketQuery{
					Query:   "give_item",
					Version: version,
					Limit:   5,
				})
				if err != nil {
					return err
				}
				if result.Count == 0 {
					return errNoHit("packet_lookup")
				}
				return nil
			},
		},
		{
			name: "registry_lookup",
			run: func(ctx context.Context) error {
				result, err := engine.LookupRegistry(ctx, query.RegistryQuery{
					Registry: "minecraft:block",
					Key:      "minecraft:stone",
					Version:  version,
				})
				if err != nil {
					return err
				}
				if result.Count == 0 {
					return errNoHit("registry_lookup")
				}
				return nil
			},
		},
		{
			name: "constraints_lookup",
			run: func(ctx context.Context) error {
				result, err := engine.CheckConstraints(ctx, query.ConstraintQuery{
					Platform: "folia",
					Version:  version,
				})
				if err != nil {
					return err
				}
				if result.Count == 0 {
					return errNoHit("constraints_lookup")
				}
				return nil
			},
		},
	}
}

// wikiWorkloads covers the two stage wiki surface: a section search and a
// bounded section read.
func wikiWorkloads(engine *query.Engine, version string) []offlineWorkload {
	return []offlineWorkload{
		{
			name: "wiki_search",
			run: func(ctx context.Context) error {
				result, err := engine.SearchWiki(ctx, query.WikiQuery{
					Query:   "handshake",
					Version: version,
					Limit:   5,
				})
				if err != nil {
					return err
				}
				if result.Count == 0 {
					return errNoHit("wiki_search")
				}
				return nil
			},
		},
		{
			name: "wiki_read_section",
			run: func(ctx context.Context) error {
				if _, err := engine.ReadWikiSection(ctx, query.WikiSectionQuery{
					Page:    "Java Edition protocol",
					Section: "Handshake",
				}); err != nil {
					return err
				}
				return nil
			},
		},
	}
}

// docsWorkloads covers the two stage vendor documentation surface: a body free
// symbol lookup and a bounded drill-down read.
func docsWorkloads(engine *query.Engine) []offlineWorkload {
	return []offlineWorkload{
		{
			name: "docs_lookup",
			run: func(ctx context.Context) error {
				result, err := engine.LookupAPI(ctx, query.APIQuery{Query: "sendMessage", Limit: 5})
				if err != nil {
					return err
				}
				if result.Count == 0 {
					return errNoHit("docs_lookup")
				}
				return nil
			},
		},
		{
			name: "docs_read_symbol",
			run: func(ctx context.Context) error {
				if _, err := engine.ReadSymbol(ctx, query.SymbolQuery{Ref: "sendMessage"}); err != nil {
					return err
				}
				return nil
			},
		},
	}
}

// diffWorkloads covers the cross-version comparison of two core packs.
func diffWorkloads(engine *query.Engine, fromVersion, toVersion string) []offlineWorkload {
	return []offlineWorkload{
		{
			name: "diff_version",
			run: func(ctx context.Context) error {
				report, err := engine.DiffVersion(ctx, query.DiffQuery{
					FromVersion: fromVersion,
					ToVersion:   toVersion,
					Topics:      "packets",
				})
				if err != nil {
					return err
				}
				if report == nil {
					return errNoHit("diff_version")
				}
				return nil
			},
		},
	}
}

// noHitError reports a workload that answered without a hit, which would make
// the measured latency meaningless.
type noHitError string

// Error implements error.
func (e noHitError) Error() string { return "latency workload " + string(e) + " returned no hit" }

// errNoHit builds a noHitError.
func errNoHit(name string) error { return noHitError(name) }

// measureWorkload warms the workload up once and then times samples calls.
func measureWorkload(tb testing.TB, workload offlineWorkload, samples int) []time.Duration {
	tb.Helper()
	ctx := context.Background()
	if err := workload.run(ctx); err != nil {
		tb.Fatalf("warm up %s: %v", workload.name, err)
	}
	durations := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		start := time.Now()
		if err := workload.run(ctx); err != nil {
			tb.Fatalf("measure %s: %v", workload.name, err)
		}
		durations = append(durations, time.Since(start))
	}
	return durations
}

// TestOfflineQueryLatencyP95 asserts the offline knowledge pack queries answer
// below the 10 ms P95 budget. Timing assertions are skipped under the race
// detector, where instrumentation multiplies every lookup.
func TestOfflineQueryLatencyP95(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("timing assertions are not meaningful under the race detector; run without -race or the BenchmarkOffline* benchmarks")
	}
	fx := newFixture(t)
	engine := openLatencyEngine(t, fx)

	workloads := make([]offlineWorkload, 0, 8)
	workloads = append(workloads, coreWorkloads(engine, fx.Version)...)
	workloads = append(workloads, wikiWorkloads(engine, fx.Version)...)
	workloads = append(workloads, docsWorkloads(engine)...)

	for _, workload := range workloads {
		workload := workload
		t.Run(workload.name, func(t *testing.T) {
			durations := measureWorkload(t, workload, latencySamples)
			got := p95(durations)
			t.Logf("%s: p95=%s (budget %s, samples %d)", workload.name, got, queryBudget, latencySamples)
			if got >= queryBudget {
				t.Fatalf("%s p95 latency = %s, want below %s", workload.name, got, queryBudget)
			}
		})
	}
}

// TestOfflineDiffVersionLatencyP95 asserts the cross-version comparison stays
// inside its own budget. It runs on a cache with two core packs, which is the
// smallest cache a comparison can work on.
func TestOfflineDiffVersionLatencyP95(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("timing assertions are not meaningful under the race detector; run without -race or the BenchmarkOffline* benchmarks")
	}
	fx := newFixture(t)
	reports := filepath.Join(fx.Root, "reports-old")
	copyTree(t, repoPath(t, "internal", "ingest", "core", "testdata", "reports"), reports)
	if err := os.WriteFile(filepath.Join(reports, "packets.json"), []byte(oldPacketsFixture), 0o644); err != nil {
		t.Fatalf("write the older packets fixture: %v", err)
	}
	fx.addCoreVersion(t, "1.20.4", "0.9.0", reports)

	engine := openLatencyEngine(t, fx)
	for _, workload := range diffWorkloads(engine, "1.20.4", fx.Version) {
		workload := workload
		t.Run(workload.name, func(t *testing.T) {
			durations := measureWorkload(t, workload, latencySamples)
			got := p95(durations)
			t.Logf("%s: p95=%s (budget %s, samples %d)", workload.name, got, diffBudget, latencySamples)
			if got >= diffBudget {
				t.Fatalf("%s p95 latency = %s, want below %s", workload.name, got, diffBudget)
			}
		})
	}
}

// BenchmarkOfflineCoreLookup benchmarks the stage one core lookups.
func BenchmarkOfflineCoreLookup(b *testing.B) {
	fx := newFixture(b)
	engine := openLatencyEngine(b, fx)
	ctx := context.Background()
	for _, workload := range coreWorkloads(engine, fx.Version) {
		workload := workload
		b.Run(workload.name, func(b *testing.B) {
			if err := workload.run(ctx); err != nil {
				b.Fatalf("warm up %s: %v", workload.name, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := workload.run(ctx); err != nil {
					b.Fatalf("run %s: %v", workload.name, err)
				}
			}
		})
	}
}

// BenchmarkOfflineWikiSearch benchmarks the two stage wiki surface.
func BenchmarkOfflineWikiSearch(b *testing.B) {
	fx := newFixture(b)
	engine := openLatencyEngine(b, fx)
	ctx := context.Background()
	for _, workload := range wikiWorkloads(engine, fx.Version) {
		workload := workload
		b.Run(workload.name, func(b *testing.B) {
			if err := workload.run(ctx); err != nil {
				b.Fatalf("warm up %s: %v", workload.name, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := workload.run(ctx); err != nil {
					b.Fatalf("run %s: %v", workload.name, err)
				}
			}
		})
	}
}

// BenchmarkOfflineDocsLookup benchmarks the two stage docs surface.
func BenchmarkOfflineDocsLookup(b *testing.B) {
	fx := newFixture(b)
	engine := openLatencyEngine(b, fx)
	ctx := context.Background()
	for _, workload := range docsWorkloads(engine) {
		workload := workload
		b.Run(workload.name, func(b *testing.B) {
			if err := workload.run(ctx); err != nil {
				b.Fatalf("warm up %s: %v", workload.name, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := workload.run(ctx); err != nil {
					b.Fatalf("run %s: %v", workload.name, err)
				}
			}
		})
	}
}

// BenchmarkOfflineDiffVersion benchmarks the cross-version comparison.
func BenchmarkOfflineDiffVersion(b *testing.B) {
	fx := newFixture(b)
	reports := filepath.Join(fx.Root, "reports-old")
	copyTree(b, repoPath(b, "internal", "ingest", "core", "testdata", "reports"), reports)
	if err := os.WriteFile(filepath.Join(reports, "packets.json"), []byte(oldPacketsFixture), 0o644); err != nil {
		b.Fatalf("write the older packets fixture: %v", err)
	}
	fx.addCoreVersion(b, "1.20.4", "0.9.0", reports)

	engine := openLatencyEngine(b, fx)
	ctx := context.Background()
	for _, workload := range diffWorkloads(engine, "1.20.4", fx.Version) {
		workload := workload
		b.Run(workload.name, func(b *testing.B) {
			if err := workload.run(ctx); err != nil {
				b.Fatalf("warm up %s: %v", workload.name, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := workload.run(ctx); err != nil {
					b.Fatalf("run %s: %v", workload.name, err)
				}
			}
		})
	}
}
