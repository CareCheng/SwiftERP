import java.net.URI

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

val passkeyOrigin = providers.gradleProperty("swifterpPasskeyOrigin").orNull
val passkeyStatements = if (passkeyOrigin == null) "[]" else {
    val domain = URI(passkeyOrigin)
    require(domain.scheme == "https" && domain.host != null && domain.userInfo == null &&
        domain.query == null && domain.fragment == null && domain.path in listOf("", "/")) {
        "swifterpPasskeyOrigin must be an HTTPS origin"
    }
    """[{\"include\":\"${passkeyOrigin.trimEnd('/')}/.well-known/assetlinks.json\"}]"""
}
val releaseKeystore = providers.gradleProperty("swifterpReleaseKeystore").orNull

android {
    namespace = "com.swifterp.android"
    compileSdk {
        version = release(37) { minorApiLevel = 2 }
    }
    buildToolsVersion = "37.0.0"
    ndkVersion = "30.0.16248370"

    externalNativeBuild {
        cmake {
            path = file("src/main/cpp/CMakeLists.txt")
            version = "3.22.1"
        }
    }

    defaultConfig {
        applicationId = "com.swifterp.android"
        minSdk = 26
        targetSdk = 37
        versionCode = 7
        versionName = "0.1.2"
        buildConfigField("boolean", "UPDATE_CANDIDATE",
            providers.gradleProperty("swifterpUpdateCandidate").orElse("false").get().toBooleanStrict().toString())
        resValue("string", "swifterp_passkey_assets", passkeyStatements)
    }
    signingConfigs {
        if (releaseKeystore != null) {
            create("release") {
                storeFile = file(releaseKeystore)
                storeType = "PKCS12"
                storePassword = providers.gradleProperty("swifterpReleaseStorePassword").orNull
                keyAlias = providers.gradleProperty("swifterpReleaseKeyAlias").orNull
                keyPassword = providers.gradleProperty("swifterpReleaseKeyPassword").orNull
            }
        }
    }
    buildTypes {
        getByName("release") {
            if (releaseKeystore != null) signingConfig = signingConfigs.getByName("release")
        }
    }
    buildFeatures {
        compose = true
        buildConfig = true
        resValues = true
    }
}

dependencies {
    implementation(platform("androidx.compose:compose-bom:2026.05.00"))
    implementation("androidx.activity:activity-compose:1.12.4")
    implementation("androidx.credentials:credentials:1.6.0")
    implementation("androidx.credentials:credentials-play-services-auth:1.6.0")
    implementation("androidx.fragment:fragment:1.8.9")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.lifecycle:lifecycle-viewmodel-ktx:2.10.0")
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
}
