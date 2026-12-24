#!/usr/bin/env bash
set -euo pipefail

root="$PWD"
cd candidates
for platform in linux-amd64 linux-arm64 macos-amd64 macos-arm64 windows-amd64 windows-arm64; do
  test -s "SwiftERP-server-$platform.tar.gz"
done
for platform in linux-amd64 linux-arm64 macos-universal windows-amd64 windows-arm64; do
  case "$platform" in
    linux-*) extension=deb ;;
    windows-*) extension=exe ;;
    macos-*) extension=dmg ;;
  esac
  test -s "SwiftERP-desktop-$platform.$extension"
done
test -s SwiftERP-android.apk
test -s SwiftERP-ios-arm64-unsigned.ipa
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
- 桌面端直接提供 Windows NSIS、Linux DEB 及 macOS Universal DMG 安装包。桌面端只检查版本并提醒，更新使用完整安装包。
- Android 提供签名 Release APK，iOS 提供 Release arm64 IPA。iOS 包在未配置 Apple 分发证书时保持未签名，交付前须由 Apple 团队签名。
- Compose 镜像为 ghcr.io/${GITHUB_REPOSITORY_OWNER,,}/swifterp-server:$GITHUB_REF_NAME。
- 服务端可在 Web 管理页启动全量更新并自动验证签名。桌面、Android 和 iOS 提供新版本与更新日志提示，安装使用平台发行包。
- 构建记录 $GITHUB_SERVER_URL/$GH_REPO/actions/runs/$GITHUB_RUN_ID。
NOTES

android="$(sed -nE 's/^[[:space:]]*versionCode = ([0-9]+)$/\1/p' "$root/Program/Phone/Android/app/build.gradle.kts")"
ios="$(sed -nE 's/^[[:space:]]*CURRENT_PROJECT_VERSION = ([0-9]+);$/\1/p' "$root/Program/Phone/iOS/SwiftERP.xcodeproj/project.pbxproj" | sort -u)"
[[ "$android" =~ ^[1-9][0-9]*$ && "$ios" =~ ^[1-9][0-9]*$ ]]
jq -n --arg version "$GITHUB_REF_NAME" --rawfile notes "$notes" --argjson android "$android" --argjson ios "$ios" \
  '{version:$version, notes:$notes, desktop:{version:$version}, android:{build:$android}, ios:{build:$ios}}' > client-updates.json

(
  cd "$root/Program/Server/SwiftERP-Server"
  go run ./cmd/release-manifest "$GITHUB_REF_NAME" deploy/update-sources.json "$root/candidates"
)

rm -f SHA256SUMS
sha256sum -- ./* > "$RUNNER_TEMP/SHA256SUMS"
mv "$RUNNER_TEMP/SHA256SUMS" .
sha256sum --check SHA256SUMS
