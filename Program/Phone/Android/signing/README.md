# SwiftERP Android 发布签名

仓库只跟踪发布证书和证书指纹。用于签名的 PKCS#12 Keystore 保存在 GitHub Actions Secrets，不进入源码、候选附件或公开 Release。

| 项目 | 值 |
| --- | --- |
| Key alias | `swifterp-release` |
| 证书 | [swifterp-release-cert.pem](swifterp-release-cert.pem) |
| DER SHA-256 | [swifterp-release-cert.sha256](swifterp-release-cert.sha256) |
| GitHub Secrets | `ANDROID_KEYSTORE_BASE64`、`ANDROID_KEY_ALIAS`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_PASSWORD` |

候选工作流使用同一 Keystore 编译 `SwiftERP-android.apk`。升级包必须继续使用这套签名，否则 Android 会拒绝覆盖安装。
