package diff

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// corpusSize is the number of records per topic and version used by the
// performance test. It is large enough to be representative of a real pack and
// small enough to keep the test fast.
const corpusSize = 120

// compareBudget is the wall clock budget for one full three topic comparison of
// two opened packs.
const compareBudget = 10 * time.Millisecond

// corpusPackets builds a realistic packet corpus. When bump is set every fourth
// packet moves to a new id, so the comparison has real work to do without
// turning the whole corpus into a diff.
func corpusPackets(bump bool) []schema.Packet {
	packets := make([]schema.Packet, 0, corpusSize)
	for i := 0; i < corpusSize; i++ {
		id := i
		if bump && i%4 == 0 {
			id += 1000
		}
		packets = append(packets, schema.Packet{
			PacketID:   id,
			Name:       fmt.Sprintf("CorpusPacket%04d", i),
			Direction:  "s2c",
			State:      "play",
			FieldCount: 3,
			FieldsJSON: `[{"name":"windowId","type":"varint"},{"name":"slot","type":"short"},{"name":"data","type":"bytes"}]`,
			Summary:    fmt.Sprintf("Corpus packet %d used by the diff performance test.", i),
		})
	}
	return packets
}

// corpusRegistries builds a realistic registry corpus with block states. When
// bump is set every eighth entry moves its protocol id.
func corpusRegistries(bump bool) []schema.RegistryEntry {
	entries := make([]schema.RegistryEntry, 0, corpusSize)
	for i := 0; i < corpusSize; i++ {
		protocolID := i
		if bump && i%8 == 0 {
			protocolID += 1000
		}
		entries = append(entries, schema.RegistryEntry{
			Registry:              "minecraft:block",
			Key:                   fmt.Sprintf("minecraft:corpus_block_%04d", i),
			NumericID:             i,
			ProtocolID:            protocolID,
			DefaultPropertiesJSON: `{"properties":{"axis":["x","y","z"]},"default":{"axis":"y"}}`,
			BlockStatesJSON: `[{"id":0,"default":false,"properties":{"axis":"x"}},
				{"id":1,"default":true,"properties":{"axis":"y"}},
				{"id":2,"default":false,"properties":{"axis":"z"}}]`,
		})
	}
	return entries
}

// corpusAPISymbols builds a realistic API surface corpus.
func corpusAPISymbols() []schema.APISymbol {
	symbols := make([]schema.APISymbol, 0, corpusSize)
	for i := 0; i < corpusSize; i++ {
		symbols = append(symbols, schema.APISymbol{
			Core: "paper", CoreVersion: "1.21.4-R0.1", Kind: "method",
			Package: "org.bukkit.entity", Owner: fmt.Sprintf("org.bukkit.entity.Corpus%03d", i/10),
			Name: fmt.Sprintf("method%04d", i), Signature: fmt.Sprintf("method%04d(int)", i),
			ReturnType: "void", ParametersJSON: `["int"]`,
		})
	}
	return symbols
}

// TestCompareWithinBudget asserts the offline comparison stays inside the
// sub-10ms budget on a representative corpus.
func TestCompareWithinBudget(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("timing assertions are not meaningful under the race detector")
	}

	fromPath := buildPack(t, schema.PackCore, fromVersion, func(d *db.DB) {
		seedPackets(t, d, corpusPackets(false))
		seedRegistries(t, d, corpusRegistries(false))
		seedAPISymbols(t, d, corpusAPISymbols())
	})
	toPath := buildPack(t, schema.PackCore, toVersion, func(d *db.DB) {
		seedPackets(t, d, corpusPackets(true))
		seedRegistries(t, d, corpusRegistries(true))
		seedAPISymbols(t, d, corpusAPISymbols())
	})

	ctx := context.Background()
	from, err := db.OpenReadOnly(fromPath)
	if err != nil {
		t.Fatalf("OpenReadOnly(from) = %v", err)
	}
	defer func() { _ = from.Close() }()
	to, err := db.OpenReadOnly(toPath)
	if err != nil {
		t.Fatalf("OpenReadOnly(to) = %v", err)
	}
	defer func() { _ = to.Close() }()

	var best time.Duration
	for i := 0; i < 10; i++ {
		start := time.Now()
		report, err := Compare(ctx, from, to, nil)
		if err != nil {
			t.Fatalf("Compare() = %v", err)
		}
		elapsed := time.Since(start)
		if i == 0 || elapsed < best {
			best = elapsed
		}
		if report.Summary.Breaking == 0 {
			t.Fatal("corpus produced no breaking changes")
		}
	}
	t.Logf("three topic comparison of %d records per topic took %s", corpusSize, best)
	if best > compareBudget {
		t.Fatalf("Compare() took %s, budget is %s", best, compareBudget)
	}
}
