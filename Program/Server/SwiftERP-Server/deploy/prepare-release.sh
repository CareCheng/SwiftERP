#!/usr/bin/env bash
set -euo pipefail

root="$PWD"
cd candidates
for platform in linux-amd64 linux-arm64 macos-amd64 macos-arm64 windows-amd64 windows-arm64; do
  test -s "SwiftERP-server-$platform.tar.gz"
done
for platform in linux-amd64 linux-arm64 macos-universal windows-amd64 windows-arm64; do
  test -s "SwiftERP-desktop-$platform.zip"
done
test -s SwiftERP-android.zip
test -s SwiftERP-ios-arm64-unsigned.zip
test "$(gh api "repos/$GH_REPO/commits/$GITHUB_REF_NAME" --jq .sha)" = "$GITHUB_SHA"
cp "$root/Program/Server/SwiftERP-Server/deploy/compose.yaml" compose.yaml
notes="$RUNNER_TEMP/release-notes.md"
changelog="$root/Program/Server/SwiftERP-Server/deploy/release-notes"
if [[ -f "$changelog/$GITHUB_REF_NAME.md" ]]; then
  cat "$changelog/$GITHUB_REF_NAME.md" > "$notes"
elif [[ -f "$changelog/${GITHUB_REF_NAME%-rc.*}.md" ]]; then
  cat "$changelog/${GITHUB_REF_NAME%-rc.*}.md" > "$notes"
else
  printf '# SwiftERP %s\n' "$GITHUB_REF_NAME" > "$notes"
fi
cat >> "$notes" <<NOTES

- 服务端包包含启动器和内嵌 Web，覆盖 Windows、macOS、Linux 的 AMD64 与 ARM64。
- 桌面端提供 Windows NSIS、Linux DEB 及 macOS Universal 应用。候选安装包的系统签名与公证按分发要求处理。
- Android 提供 Debug APK 与未签名 Release APK，iOS 提供未签名设备包。
- Compose 镜像为 ghcr.io/${GITHUB_REPOSITORY_OWNER,,}/swifterp-server:$GITHUB_REF_NAME。
- 服务端签名更新：$SERVER_SIGNED。桌面签名更新：$DESKTOP_SIGNED。
- 构建记录 $GITHUB_SERVER_URL/$GH_REPO/actions/runs/$GITHUB_RUN_ID。
NOTES

android="$(sed -nE 's/^[[:space:]]*versionCode = ([0-9]+)$/\1/p' "$root/Program/Phone/Android/app/build.gradle.kts")"
ios="$(sed -nE 's/^[[:space:]]*CURRENT_PROJECT_VERSION = ([0-9]+);$/\1/p' "$root/Program/Phone/iOS/SwiftERP.xcodeproj/project.pbxproj" | sort -u)"
[[ "$android" =~ ^[1-9][0-9]*$ && "$ios" =~ ^[1-9][0-9]*$ ]]
jq -n --arg version "$GITHUB_REF_NAME" --rawfile notes "$notes" --argjson android "$android" --argjson ios "$ios" \
  '{version:$version, notes:$notes, android:{build:$android}, ios:{build:$ios}}' > client-updates.json

if [[ "$SERVER_SIGNED" == true ]]; then
  (
    cd "$root/Program/Server/SwiftERP-Server"
    go run ./cmd/release-manifest "$GITHUB_REF_NAME" deploy/update-sources.json "$root/candidates"
  )
fi

if [[ "$DESKTOP_SIGNED" == true ]]; then
  python3 - "$notes" <<'PY'
import json
import os
import sys
from pathlib import Path

repo = os.environ["GH_REPO"]
tag = os.environ["GITHUB_REF_NAME"]
assets = {
    "linux-x86_64": "linux-amd64.deb",
    "linux-aarch64": "linux-arm64.deb",
    "windows-x86_64": "windows-amd64.exe",
    "windows-aarch64": "windows-arm64.exe",
    "darwin-x86_64": "macos-universal.app.tar.gz",
    "darwin-aarch64": "macos-universal.app.tar.gz",
}
platforms = {}
for platform, asset in assets.items():
    file = Path(f"SwiftERP-update-{asset}")
    if not file.is_file() or not file.stat().st_size:
        raise SystemExit(f"Missing update artifact {file}")
    signature = file.with_name(file.name + ".sig").read_text(encoding="utf-8").strip()
    if not signature:
        raise SystemExit(f"Missing update signature for {file}")
    platforms[platform] = {
        "url": f"https://github.com/{repo}/releases/download/{tag}/{file.name}",
        "signature": signature,
    }
Path("desktop-update.json").write_text(json.dumps({
    "version": tag.removeprefix("v"),
    "notes": Path(sys.argv[1]).read_text(encoding="utf-8"),
    "platforms": platforms,
}, ensure_ascii=False), encoding="utf-8")
PY
fi
rm -f SHA256SUMS
sha256sum -- ./* > "$RUNNER_TEMP/SHA256SUMS"
mv "$RUNNER_TEMP/SHA256SUMS" .
sha256sum --check SHA256SUMS
