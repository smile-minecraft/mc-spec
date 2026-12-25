package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// benchmarkTopics is the number of distinct topics the benchmark corpus is
// spread over, so a topic query matches a realistic slice of the index.
const benchmarkTopics = 100

// benchmarkPackets builds a corpus of n packets that look like real protocol
// data: a unique name, a topic bucket and a sentence of prose.
func benchmarkPackets(n int) []schema.Packet {
	packets := make([]schema.Packet, 0, n)
	for i := 0; i < n; i++ {
		packets = append(packets, schema.Packet{
			PacketID:   i + 1,
			Name:       fmt.Sprintf("SetContainerSlot%05d", i),
			Direction:  "s2c",
			State:      "play",
			FieldCount: 4,
			FieldsJSON: `[{"name":"windowId","type":"varint"},{"name":"slot","type":"short"}]`,
			Summary: fmt.Sprintf("Topic%d packet that updates slot %d of an open container window.",
				i%benchmarkTopics, i),
		})
	}
	return packets
}

// benchmarkQueries are the typical query shapes: a single hit, a topic slice,
// a prefix query and a common term.
func benchmarkQueries() []string {
	return []string{
		"setcontainerslot00042",
		"topic42",
		"topic7*",
		"container window",
	}
}

// newBenchmarkDB returns an in-memory pack seeded with a packet corpus.
func newBenchmarkDB(b *testing.B, n int) *DB {
	b.Helper()
	d, err := OpenMemory()
	if err != nil {
		b.Fatalf("OpenMemory() = %v", err)
	}
	b.Cleanup(func() {
		if err := d.Close(); err != nil {
			b.Errorf("Close() = %v", err)
		}
	})
	meta := schema.NewPackMetadata(schema.PackCore, testVersion, "bench")
	if err := d.SetPackMetadata(context.Background(), meta); err != nil {
		b.Fatalf("SetPackMetadata() = %v", err)
	}
	if err := d.UpsertPackets(context.Background(), benchmarkPackets(n)); err != nil {
		b.Fatalf("UpsertPackets() = %v", err)
	}
	return d
}

func BenchmarkSearchPacketsBM25(b *testing.B) {
	for _, corpus := range []int{500, 5000} {
		b.Run(fmt.Sprintf("corpus_%d", corpus), func(b *testing.B) {
			d := newBenchmarkDB(b, corpus)
			ctx := context.Background()
			queries := benchmarkQueries()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := d.SearchPackets(ctx, queries[i%len(queries)], 10); err != nil {
					b.Fatalf("SearchPackets() = %v", err)
				}
			}
		})
	}
}

// BenchmarkSearchPacketsBM25WorstCase measures the shape that has to score and
// sort every document in the index. It is reported for visibility and is not
// part of the latency budget of a typical query.
func BenchmarkSearchPacketsBM25WorstCase(b *testing.B) {
	d := newBenchmarkDB(b, 5000)
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := d.SearchPackets(ctx, "container window", 10); err != nil {
			b.Fatalf("SearchPackets() = %v", err)
		}
	}
}

func BenchmarkUpsertPackets(b *testing.B) {
	ctx := context.Background()
	d, err := OpenMemory()
	if err != nil {
		b.Fatalf("OpenMemory() = %v", err)
	}
	defer func() {
		if err := d.Close(); err != nil {
			b.Errorf("Close() = %v", err)
		}
	}()
	if err := d.SetPackMetadata(ctx, schema.NewPackMetadata(schema.PackCore, testVersion, "bench")); err != nil {
		b.Fatalf("SetPackMetadata() = %v", err)
	}

	const batch = 100
	packets := benchmarkPackets(batch)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		packets[0].PacketID = i + 1
		if err := d.UpsertPackets(ctx, packets); err != nil {
			b.Fatalf("UpsertPackets() = %v", err)
		}
	}
}

func BenchmarkEscapeFTS5Query(b *testing.B) {
	query := "SetContainerSlot container slot*"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if EscapeFTS5Query(query) == "" {
			b.Fatal("EscapeFTS5Query() returned an empty expression")
		}
	}
}

func BenchmarkPacketByID(b *testing.B) {
	d := newBenchmarkDB(b, 5000)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := d.PacketByID(ctx, testVersion, "s2c", 42); err != nil {
			b.Fatalf("PacketByID() = %v", err)
		}
	}
}
