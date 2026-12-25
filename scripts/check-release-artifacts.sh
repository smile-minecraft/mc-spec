#!/usr/bin/env bash
# Guards the packaged mc-spec knowledge pack release artifacts.
#
# Usage: scripts/check-release-artifacts.sh [release-dir]
#
# The script fails when the release directory carries anything that may not be
# published: a file that is not a packaged pack, an unexpected name, a
# local-only vanilla-src or local-src artifact, a decompiled .java file, a
# manifest that disagrees with the assets, a wrong checksum, or a release
# directory that Git would track.
set -euo pipefail

dir="${1:-dist/packs}"

if [[ ! -d "$dir" ]]; then
  echo "release guard: $dir is not a directory" >&2
  exit 1
fi

python3 - "$dir" <<'PY'
import gzip
import hashlib
import json
import os
import sys

RELEASE_KINDS = ("core", "wiki", "docs")
MANIFEST = "manifest.json"
CHECKSUM_SUFFIX = ".sha256"
SQLITE_MAGIC = b"SQLite format 3\x00"

directory = sys.argv[1]
problems = []


def fail(message):
    problems.append(message)


entries = sorted(os.listdir(directory))
for entry in entries:
    path = os.path.join(directory, entry)
    if os.path.isdir(path):
        fail("release directory contains a subdirectory: " + entry)
        continue
    lowered = entry.lower()
    if "vanilla" in lowered or "local-src" in lowered:
        fail("local-only artifact name in release directory: " + entry)
    if lowered.endswith(".java"):
        fail("decompiled java file in release directory: " + entry)
    if not (entry == MANIFEST or entry.endswith(".db.gz") or entry.endswith(".db.gz" + CHECKSUM_SUFFIX)):
        fail("unexpected release asset: " + entry)

manifest_path = os.path.join(directory, MANIFEST)
if not os.path.isfile(manifest_path):
    fail("release directory has no " + MANIFEST)
else:
    with open(manifest_path, "rb") as handle:
        raw = handle.read()
    try:
        manifest = json.loads(raw.decode("utf-8"))
    except ValueError as error:
        manifest = None
        fail("manifest is not valid JSON: %s" % error)
    if isinstance(manifest, dict):
        if int(manifest.get("schema_version") or 0) <= 0:
            fail("manifest has no schema_version")
        version = manifest.get("minecraft_version") or ""
        if not version:
            fail("manifest has no minecraft_version")
        packs = manifest.get("packs") or []
        if not isinstance(packs, list) or not packs:
            fail("manifest lists no packs")
            packs = []
        seen = set()
        for artifact in packs:
            kind = artifact.get("kind") or ""
            asset = artifact.get("path") or ""
            digest = (artifact.get("sha256") or "").lower()
            size = int(artifact.get("size_bytes") or 0)
            if kind not in RELEASE_KINDS:
                fail("manifest ships an unsupported pack kind: %r" % kind)
                continue
            if artifact.get("local_only"):
                fail("manifest ships a local-only pack: " + kind)
            if kind in seen:
                fail("manifest ships %s twice" % kind)
            seen.add(kind)
            if "/" in asset or "\\" in asset or ".." in asset:
                fail("manifest asset path escapes the release: " + asset)
            if not asset.endswith(".db.gz"):
                fail("manifest asset is not a compressed pack: " + asset)
            if not asset.startswith(kind + "-" + version + "."):
                fail("manifest asset %s does not match version %s" % (asset, version))
            if not artifact.get("license") or not artifact.get("authority_tier"):
                fail("manifest artifact %s carries no license or authority tier" % asset)
            asset_path = os.path.join(directory, asset)
            if not os.path.isfile(asset_path):
                fail("manifest asset is missing: " + asset)
                continue
            with open(asset_path, "rb") as handle:
                payload = handle.read()
            actual = hashlib.sha256(payload).hexdigest()
            if actual != digest:
                fail("manifest digest mismatch for %s" % asset)
            if len(payload) != size:
                fail("manifest size mismatch for %s" % asset)
            checksum_path = asset_path + CHECKSUM_SUFFIX
            if not os.path.isfile(checksum_path):
                fail("checksum file is missing: " + asset + CHECKSUM_SUFFIX)
            else:
                with open(checksum_path, "r", encoding="utf-8") as handle:
                    line = handle.read().strip()
                expected = "%s  %s" % (actual, asset)
                if line != expected:
                    fail("checksum file does not match %s" % asset)
            try:
                plain = gzip.decompress(payload)
            except Exception as error:  # noqa: BLE001 - the reason is reported
                fail("asset %s is not a gzip stream: %s" % (asset, error))
                continue
            if not plain.startswith(SQLITE_MAGIC):
                fail("asset %s does not decompress to a SQLite pack" % asset)
        for kind in RELEASE_KINDS:
            if kind not in seen:
                fail("manifest is missing the %s pack" % kind)
    elif manifest is not None:
        fail("manifest is not a JSON object")

if problems:
    for problem in sorted(set(problems)):
        sys.stderr.write("release guard: %s\n" % problem)
    sys.exit(1)
print("release guard: %s carries only distributable knowledge packs" % directory)
PY

# The release directory must never be something Git would commit. Artifacts
# inside a working tree have to be ignored, and nothing inside the directory
# may show up as a pending change.
if repo_root="$(git rev-parse --show-toplevel 2>/dev/null)"; then
  abs_dir="$(cd "$dir" && pwd -P)"
  abs_root="$(cd "$repo_root" && pwd -P)"
  case "$abs_dir" in
    "$abs_root"*)
      if ! git check-ignore -q "$abs_dir"; then
        echo "release guard: $dir is inside the repository and not ignored by Git" >&2
        exit 1
      fi
      pending="$(git status --porcelain -- "$abs_dir")"
      if [[ -n "$pending" ]]; then
        echo "release guard: $dir has pending Git changes:" >&2
        echo "$pending" >&2
        exit 1
      fi
      ;;
  esac
fi

echo "release guard: $dir is clean"
