fn main() {
    let os = std::env::var("CARGO_CFG_TARGET_OS").unwrap_or_default();
    if os == "windows" {
        println!("cargo:rerun-if-changed=src/passkey_windows.cpp");
        cc::Build::new()
            .cpp(true)
            .file("src/passkey_windows.cpp")
            .compile("swifterp_passkey");
    } else if os == "macos" {
        println!("cargo:rerun-if-changed=src/passkey_macos.m");
        cc::Build::new()
            .file("src/passkey_macos.m")
            .flag("-fobjc-arc")
            .compile("swifterp_passkey");
        println!("cargo:rustc-link-lib=framework=AuthenticationServices");
        println!("cargo:rustc-link-lib=framework=AppKit");
        println!("cargo:rustc-link-lib=framework=Foundation");
    }
    tauri_build::build();
}
