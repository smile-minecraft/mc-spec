English | [繁體中文](./README.zh-TW.md)

# mc-spec

**Offline, sub-10ms read-only Minecraft knowledge engine (Go + pure-Go SQLite FTS5) with CLI and MCP server for protocol packets, registries, server APIs, cleaned wiki mechanics, and cross-version structural diffs.**

`mc-spec` is the read-only knowledge layer of the `smile-minecraft` 4-repo AI-agent automation toolchain—working alongside [mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve), [mc-asset](https://github.com/smile-minecraft/mc-asset), and [BloodCraft](https://github.com/smile-minecraft/BloodCraft).

> **Project Status**: Early scaffold (`v0.0.1-dev`). Core architecture and Phase 2 implementation plans are active; SQLite FTS5 engine, knowledge pack pipelines, and CLI/MCP surfaces are being built incrementally.

## Architecture Highlights

- **Single Static Go Binary (`CGO_ENABLED=0`)**: Compiles into a zero-dependency native binary (~10–15 MB) running directly on macOS, Linux, and Windows with instant startup (no Docker required).
- **Pure-Go SQLite FTS5 (`modernc.org/sqlite`)**: Uses deterministic BM25 full-text search without Vector DBs, external services, or Embedding API keys—achieving 5–10 ms offline queries and direct `.db`-to-`.db` cross-version structural diffs (`diff-version`).
- **Four Modular Offline Knowledge Packs** (cached locally under `~/.cache/mc-spec/`):
  - **`core`** *(default)*: Mojang Data Generator `reports/` (blocks, registries, packets, commands, tags), exact packet schemas, and curated core constraint rules (e.g., Folia thread boundaries, 1.20.5+ Data Components migration).
  - **`wiki`**: Cleaned `minecraft.wiki` (CC BY-SA 3.0, including integrated `wiki.vg` protocol docs) with Bedrock-only sections, Trivia, Galleries, and verbose History stripped, chunked at `Page > Section` granularity with source page & license attribution.
  - **`docs`**: Paper/Folia official docs & Javadoc, Adventure/MiniMessage docs, and PumpkinMC Docs + Rustdoc JSON (preserving `Deprecated` annotations and replacements).
  - **`vanilla-src`** *(strictly local-only)*: Generated locally via Vineflower + official Mojang mappings into `~/.cache/mc-spec/local-src/`. **Never committed, packaged, or redistributed.**
- **Context-Explosion Guardrails & Authority Hierarchy**:
  - **Two-Stage Lookup (Summary First, Drill-down On Demand)**: Search tools return concise Top-K signatures/section summaries first; drill-down tools fetch a single section or method snippet (default max 120 lines).
  - **Explicit Authority Tiers**: Tier 1 (`core` + local `vanilla-src`) > Tier 2 (`wiki` + `docs`) > Final Arbiter (live dual-server diff via `mc-dev-serve` + `BloodCraft`).

## Planned CLI & MCP Surface

Every CLI command supports `--json` and shares the same SQLite FTS5 query engine with `mc-spec mcp` (stdio):

| CLI Command | MCP Tool | Description |
| --- | --- | --- |
| `mc-spec sync` | `spec_sync` | Download or sync versioned knowledge packs (`core`, `wiki`, `docs`) to local cache |
| `mc-spec index-vanilla` | *(local CLI)* | Download vanilla `server.jar` + mappings locally and build private Vineflower FTS5 index |
| `mc-spec packet` | `spec_lookup_packet` | Look up exact packet ID, direction (`c2s`/`s2c`), field layout, and data types |
| `mc-spec registry` | `spec_lookup_registry` | Look up Registry IDs, block states, and default properties |
| `mc-spec api` | `spec_lookup_api` / `spec_read_symbol` | Two-stage lookup for Paper/Folia/Adventure/PumpkinMC API signatures and deprecations |
| `mc-spec wiki` | `spec_search_wiki` / `spec_read_wiki_section` | Two-stage search and section-level read of cleaned `minecraft.wiki` (CC BY-SA 3.0) |
| `mc-spec constraints` | `spec_check_constraints` | Retrieve thread-safety and version migration rules for a target core and version |
| `mc-spec diff-version` | `spec_diff_version` | Diff two version `.db` packs directly to list breaking changes across packets/registries/APIs |
| `mc-spec vanilla` | `spec_search_vanilla` | Query the strictly local private decompiled vanilla index |

## Ecosystem

- **[mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve)**: Single-container multi-server Docker sandbox, CLI, and MCP control plane.
- **[mc-asset](https://github.com/smile-minecraft/mc-asset)**: Deterministic Minecraft pixel-art, 3D model, animation, and resource-pack toolchain.
- **[BloodCraft](https://github.com/smile-minecraft/BloodCraft)**: Zero-GC headless Minecraft bot engine for live-server verification, packet tracing, and load testing.

## Development

```bash
go test -race ./...
go build ./cmd/mc-spec
```

## License & Attribution

- Code is licensed under the [MIT License](./LICENSE).
- Cleaned `wiki` knowledge pack content derives from [minecraft.wiki](https://minecraft.wiki) under **CC BY-SA 3.0**, with source page names and license attribution preserved in query results.
- `vanilla-src` indexing operates strictly locally on the user's machine and is never redistributed by this project.
