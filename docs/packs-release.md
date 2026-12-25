# Knowledge pack release pipeline

`mc-spec` ships its distributable knowledge packs as GitHub Releases. This
document describes the pipeline, the artifacts it publishes and the guards that
keep the strictly local `vanilla-src` index out of every release.

## Workflow

[.github/workflows/packs-release.yml](../.github/workflows/packs-release.yml)
builds, guards and publishes the packs.

| Trigger | What it does |
| --- | --- |
| `schedule` (Mondays 04:00 UTC) | Packages and guards the packs, uploads them as a workflow artifact. Never publishes a release. |
| `workflow_dispatch` with `publish: false` (default) | Same as the scheduled run, on demand. |
| `workflow_dispatch` with `publish: true` on `main` | Also publishes the packaged artifacts as a GitHub Release. |

Jobs:

1. **package** — runs `go test ./tests -run '^TestReleasePackaging$'` with
   `MC_SPEC_RELEASE_DIR` pointing at `dist/packs`, guards the directory with
   `scripts/check-release-artifacts.sh`, asserts
   `TestRepoRootHasNoVanillaLeak` (the repository itself carries no local-only
   artifact) and uploads `dist/packs` as the `knowledge-packs` artifact.
2. **publish** — downloads the artifact, re-runs the guard, derives the release
   tag `v<minecraft_version>` from `manifest.json` and creates or updates the
   release with `gh`. Requires the `contents: write` permission of the
   workflow token.

## Artifacts

| Asset | Content |
| --- | --- |
| `core-<version>.db.gz` | Core pack: Mojang data generator reports, packet schemas and the curated constraint rule library (MIT) |
| `wiki-<version>.db.gz` | Wiki pack: cleaned `minecraft.wiki` sections (CC BY-SA 3.0) |
| `docs-<version>.db.gz` | Docs pack: Paper, Folia, Adventure, MiniMessage and PumpkinMC documentation (MIT) |
| `<asset>.sha256` | `sha256sum` compatible checksum file: `<digest>  <asset>` |
| `manifest.json` | Pack manifest: kind, version, license, authority tier, size and SHA-256 of every asset |

Every pack asset is a gzip stream that decompresses to one SQLite database. The
digest and the size recorded in `manifest.json` describe the compressed asset,
which is exactly what `mc-spec sync` verifies after downloading it.

`manifest.json` follows the same shape the local cache uses:

```json
{
  "schema_version": 1,
  "minecraft_version": "1.21",
  "generated_at": "2024-06-13T00:00:00Z",
  "generator": "mc-spec-release",
  "packs": [
    {
      "kind": "core",
      "minecraft_version": "1.21",
      "pack_version": "1.0.0",
      "path": "core-1.21.db.gz",
      "sha256": "…",
      "size_bytes": 26653,
      "license": "MIT",
      "source": "Mojang data generator reports",
      "authority_tier": "primary",
      "local_only": false
    }
  ]
}
```

## Guards

`scripts/check-release-artifacts.sh [release-dir]` fails when the release
directory carries anything that may not be published:

- a subdirectory, or a file that is not `manifest.json`, `*.db.gz` or
  `*.db.gz.sha256`;
- a name containing `vanilla` or `local-src`, or a `.java` file (decompiled
  vanilla source);
- a manifest entry that is not `core`, `wiki` or `docs`, that is marked
  `local_only`, that repeats a pack kind, that is missing a license or an
  authority tier, or whose `path` escapes the release directory;
- a digest, a size or a checksum file that disagrees with the asset;
- an asset that does not decompress to a SQLite database;
- a release directory inside the repository that Git would track or that has
  pending changes.

The Go side runs the same audit: `vanilla.AuditNoLeak` (see
`TestRepoRootHasNoVanillaLeak` and `TestReleasePackaging`) reports a
`local-src` or `vanilla-src` directory, a SQLite pack carrying decompiled rows
and a Java file with decompiler markers.

`vanilla-src` is never built in CI: it is produced only on a developer machine
by `mc-spec index-vanilla` into `~/.cache/mc-spec/local-src/` and is never
committed, packaged or redistributed.

## Consuming a release

```bash
mc-spec sync --version 1.21
```

`mc-spec sync` fetches
`https://github.com/smile-minecraft/mc-spec/releases/download/v1.21/manifest.json`,
downloads the packs it lists, verifies the SHA-256 of the downloaded bytes,
decompresses them and installs them atomically under
`~/.cache/mc-spec/packs/<kind>/<pack_version>.db`.

## Reproducing locally

```bash
MC_SPEC_RELEASE_DIR="$(pwd)/dist/packs" \
  go test ./tests -run '^TestReleasePackaging$' -v
./scripts/check-release-artifacts.sh "$(pwd)/dist/packs"
```

The packaging test asserts that two packaging runs of the same packs produce
byte identical assets, and `TestReleaseArtifactsSyncBackIntoCache` serves the
packaged directory over HTTP and runs the real sync pipeline against it, so the
published layout is proven to be what `mc-spec sync` consumes.

`dist/` is ignored by Git, so the packaged artifacts are never committed.
