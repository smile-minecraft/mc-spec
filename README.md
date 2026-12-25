English | [繁體中文](./README.zh-TW.md)

# mc-spec

**Offline, sub-10 ms read-only Minecraft knowledge engine (Go + pure-Go SQLite FTS5) with a CLI and an MCP server for protocol packets, registries, server APIs, cleaned wiki mechanics, and cross-version structural diffs.**

`mc-spec` is the read-only knowledge layer of the `smile-minecraft` 4-repo AI-agent automation toolchain—working alongside [mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve), [mc-asset](https://github.com/smile-minecraft/mc-asset), and [BloodCraft](https://github.com/smile-minecraft/BloodCraft).

> **Project Status**: `v0.0.1-dev`. The SQLite FTS5 query engine, the `core` / `wiki` / `docs` knowledge pack pipelines, the CLI and the MCP server are implemented and covered by an offline test suite. The `vanilla-src` index stays strictly local.

## Architecture Highlights

- **Single Static Go Binary (`CGO_ENABLED=0`)**: Compiles into a zero-dependency native binary running directly on macOS, Linux, and Windows with instant startup (no Docker required).
- **Pure-Go SQLite FTS5 (`modernc.org/sqlite`)**: Deterministic BM25 full-text search without Vector DBs, external services, or Embedding API keys—offline queries stay below 10 ms at the 95th percentile, and `.db`-to-`.db` cross-version structural diffs (`diff-version`) need no server.
- **Modular Offline Knowledge Packs** (cached under `~/.cache/mc-spec/`, overridable with `--cache-dir` or `MC_SPEC_CACHE_DIR`):
  - **`core`** *(default)*: Mojang Data Generator `reports/` (blocks, registries, packets, commands, tags), exact packet schemas, and curated core constraint rules (Folia threading, Paper API, 1.20.5+ Data Components migrations). License: MIT. Authority tier: `primary`.
  - **`wiki`**: Cleaned `minecraft.wiki` (including the integrated `wiki.vg` protocol docs) with Bedrock-only sections, Trivia, Galleries, and verbose History stripped, chunked at `Page > Section` granularity. License: **CC BY-SA 3.0**; the source page, section title and attribution travel with every result. Authority tier: `secondary`.
  - **`docs`**: Paper / Folia documentation and Javadoc, Adventure / MiniMessage docs, and PumpkinMC Docs + Rustdoc JSON, preserving `Deprecated` markers and replacements. License: MIT. Authority tier: `secondary`.
  - **`vanilla-src`** *(strictly local-only)*: Built on the developer's machine by `mc-spec index-vanilla` from Vineflower and official Mojang mappings into `~/.cache/mc-spec/local-src/<version>.db`. **Never committed, never packaged, never published**; it is the only pack with no MCP indexing tool and no release asset. Authority tier: `primary`.

## Context-Explosion Guardrails & Authority Hierarchy

- **Two-Stage Lookup (Summary First, Drill-down On Demand)**: search tools return Top-K summaries only (default 10, capped at 100) and never a documentation body; drill-down tools read one record per call and are capped at **120 lines** (`--max-lines` may lower the budget but never raise it).
- **Explicit Authority Tiers**: every response carries its tier and license—`primary` (`core` + local `vanilla-src`) > `secondary` (`wiki` + `docs`) > `arbiter` (live dual-server diff via `mc-dev-serve` + `BloodCraft`).

## CLI Surface

Every command supports `--json` for a structured document (errors become a JSON object on stderr) and a compact human rendering otherwise. Exit codes: `0` success, `1` runtime error, `2` usage error.

Shared query flags: `--json`, `--cache-dir DIR`, `--version VER`, `--limit N`, `--max-lines N`.

| CLI Command | MCP Tool | Command-specific flags | Description |
| --- | --- | --- | --- |
| `mc-spec sync` | `spec_sync` | `--pack`, `--force`, `--base-url`, `--tag` | Download and verify the `core`, `wiki` and `docs` packs from GitHub Releases into the local cache; packs whose local copy already matches its SHA-256 are skipped |
| `mc-spec index-vanilla` | *(local CLI only)* | `--version` (required) | Download vanilla `server.jar` + mappings locally and build the private Vineflower FTS5 index |
| `mc-spec packet` | `spec_lookup_packet` | `--direction`, `--state` | Look up exact packet ID, direction (`c2s`/`s2c`), field count and data types |
| `mc-spec registry` | `spec_lookup_registry` | `--registry`, `--key`, `--protocol-id`, `--numeric-id` | Look up Registry IDs, block states and default properties |
| `mc-spec api` | `spec_lookup_api` / `spec_read_symbol` | `--module`, `--deprecated`, `--read`, `--offset` | Two-stage lookup of Paper/Folia/Adventure/MiniMessage/PumpkinMC API signatures and deprecations |
| `mc-spec wiki` | `spec_search_wiki` / `spec_read_wiki_section` | `--page`, `--section` | Two-stage search and section-level read of the cleaned `minecraft.wiki` pack (CC BY-SA 3.0) |
| `mc-spec constraints` | `spec_check_constraints` | `--platform`, `--severity`, `--category` | Retrieve thread-safety and version migration rules for a target core and version |
| `mc-spec diff-version` | `spec_diff_version` | `--from`, `--to`, `--topic` / `--topics`, `--from-path`, `--to-path` | Diff two version `.db` packs directly and list added, removed, changed and breaking differences |
| `mc-spec vanilla` | `spec_search_vanilla` | `--class`, `--method`, `--descriptor`, `--read`, `--start-line` | Query the strictly local private decompiled vanilla index |
| `mc-spec mcp` | *(stdio transport)* | shared query flags | Serve the query engine over MCP (JSON-RPC 2.0 on stdio) |
| `mc-spec version`, `mc-spec help` | — | — | Print the version or the command overview |

Examples:

```bash
mc-spec sync --version 1.21
mc-spec packet --version 1.21 --json "add entity"
mc-spec api --json --limit 5 "sendMessage"
mc-spec api --json --read "sendMessage" --max-lines 40
mc-spec wiki --json "protocol"
mc-spec constraints --platform folia --severity error
mc-spec diff-version --from 1.20.4 --to 1.21 --topic packets,registries
```

## MCP Surface

`mc-spec mcp` publishes exactly 10 tools over JSON-RPC 2.0 on stdio, and they
answer with the same shapes, the same authority tiers and the same 120 line
drill-down budget as the CLI:

| MCP Tool | Stage | Purpose |
| --- | --- | --- |
| `spec_sync` | — | Download and verify the `core`, `wiki` and `docs` packs from GitHub Releases |
| `spec_lookup_packet` | one | Top-K packet summaries by numeric id, exact name or free text |
| `spec_lookup_registry` | one | Top-K registry entry summaries by registry type, key, protocol id, numeric id or keyword |
| `spec_lookup_api` | one | Top-K vendor documentation digests (signature, module, deprecation, replacement) |
| `spec_read_symbol` | two | Documentation of one symbol by id, signature or name, capped at 120 lines |
| `spec_search_wiki` | one | Top-K wiki section summaries with source page, section title and CC BY-SA 3.0 attribution |
| `spec_read_wiki_section` | two | One cleaned `Page > Section` chunk, capped at 120 lines, with its attribution |
| `spec_check_constraints` | one | Curated core constraint rules by platform, severity, category or keyword |
| `spec_diff_version` | one | Compare two core packs of the local cache (packets, registries, API symbols) |
| `spec_search_vanilla` | one / two | Search the strictly local decompiled vanilla index and read one bounded snippet |

`index-vanilla` is intentionally absent from the MCP surface: it downloads and
decompiles a large artifact and stays a local CLI command.

## Knowledge Pack Releases

Knowledge packs are published as GitHub Releases by
[.github/workflows/packs-release.yml](./.github/workflows/packs-release.yml)
(scheduled weekly and on `workflow_dispatch`): `core-<version>.db.gz`,
`wiki-<version>.db.gz`, `docs-<version>.db.gz`, a `sha256sum` compatible
`.sha256` file per asset and a `manifest.json`. `scripts/check-release-artifacts.sh`
guards the release directory and refuses to publish anything else—no
`vanilla-src`, no `local-src` and no decompiled `.java` file can reach a
release. See [docs/packs-release.md](./docs/packs-release.md) for the full
pipeline description.

## Ecosystem

- **[mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve)**: Single-container multi-server Docker sandbox, CLI, and MCP control plane.
- **[mc-asset](https://github.com/smile-minecraft/mc-asset)**: Deterministic Minecraft pixel-art, 3D model, animation, and resource-pack toolchain.
- **[BloodCraft](https://github.com/smile-minecraft/BloodCraft)**: Zero-GC headless Minecraft bot engine for live-server verification, packet tracing, and load testing.

## Development

```bash
scripts/verify.sh                  # gofmt, go vet, go test -race ./..., CGO_ENABLED=0 go build ./...
go test -race ./...
go test -bench=BenchmarkOffline -benchmem ./tests/...
go build ./cmd/mc-spec
go run ./cmd/mc-spec-builder core --version 1.21 \
  --reports <reports-dir> --constraints data/constraints --out dist/core --gzip
```

`scripts/verify.sh` is the single entry point of the checks CI runs: formatting,
vet, the race test suite and a static `CGO_ENABLED=0` build. The offline
latency benchmarks (`BenchmarkOffline*`) and the `TestOfflineQueryLatencyP95`
assertion keep the pack queries below the 10 ms P95 budget.

## License & Attribution

- Code is licensed under the [MIT License](./LICENSE).
- Cleaned `wiki` knowledge pack content derives from [minecraft.wiki](https://minecraft.wiki) under **CC BY-SA 3.0**, with source page names and license attribution preserved in every query result.
- `vanilla-src` indexing operates strictly locally on the user's machine and is never redistributed by this project.
