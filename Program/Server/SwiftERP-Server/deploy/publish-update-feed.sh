#!/usr/bin/env bash
set -euo pipefail

candidates="$(realpath "${1:-candidates}")"
feed="$(mktemp -d)"
trap 'rm -rf "$feed"' EXIT
git -C "$feed" init --quiet --initial-branch=update-feed
git -C "$feed" remote add origin "${GITHUB_SERVER_URL:-https://github.com}/$GH_REPO.git"
git -C "$feed" config --local --add credential.helper ''
git -C "$feed" config --local --add credential.helper '!gh auth git-credential'
if git -C "$feed" ls-remote --exit-code origin refs/heads/update-feed >/dev/null; then
  git -C "$feed" fetch --quiet --depth=1 origin refs/heads/update-feed
  git -C "$feed" reset --quiet --hard FETCH_HEAD
else
  status=$?
  if [[ "$status" != 2 ]]; then exit "$status"; fi
fi

python3 - "$feed" "$candidates" "$GITHUB_REF_NAME" <<'PY'
import json
from pathlib import Path
import re
import shutil
import sys

root, candidates = map(Path, sys.argv[1:3])
tag = sys.argv[3]
tag_format = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.([1-9][0-9]*))?")

def rank(version):
    match = tag_format.fullmatch(version)
    if match is None:
        raise SystemExit(f"Invalid SwiftERP tag: {version}")
    major, minor, patch, candidate = match.groups()
    return (int(major), int(minor), int(patch), candidate is None, int(candidate or 0))

version = rank(tag)
mobile = candidates / "client-updates.json"
desktop = candidates / "desktop-update.json"
if json.loads(mobile.read_bytes())["version"] != tag or json.loads(desktop.read_bytes())["version"] != tag[1:]:
    raise SystemExit("Update manifest version does not match the published tag")

history = root / "versions" / tag
history.mkdir(parents=True, exist_ok=True)
shutil.copyfile(candidates / "server-update.json", history / "server-update.json")
for channel in (["stable", "rc"] if version[3] else ["rc"]):
    target = root / channel
    current = target / mobile.name
    if current.exists() and rank(json.loads(current.read_bytes())["version"]) > version:
        continue
    target.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(mobile, current)
    shutil.copyfile(desktop, target / desktop.name)
PY

git -C "$feed" add --all
if ! git -C "$feed" diff --cached --quiet; then
  git -C "$feed" -c user.name=SwiftERP -c 'user.email=41898282+github-actions[bot]@users.noreply.github.com' \
    -c commit.gpgSign=false commit --quiet -m "Publish update metadata for $GITHUB_REF_NAME"
  git -C "$feed" push origin HEAD:refs/heads/update-feed
fi
