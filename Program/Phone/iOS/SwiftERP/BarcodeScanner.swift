import AVFoundation
import SwiftUI
import Vision
import VisionKit

struct ScanButton: View {
    var label = "扫码"
    let maxBytes: Int
    var qrOnly = false
    let onScan: (String) -> Void
    @State private var presented = false

    var body: some View {
        Button { presented = true } label: { Image(systemName: "barcode.viewfinder").accessibilityHidden(true) }
            .accessibilityLabel(label)
            .buttonStyle(SwiftAction())
            .fixedSize(horizontal: true, vertical: false)
            .fullScreenCover(isPresented: $presented) {
                ScanScreen(title: label, maxBytes: maxBytes, qrOnly: qrOnly, close: { presented = false }) { value in
                    guard presented else { return }
                    onScan(value)
                    presented = false
                }
            }
    }
}

private struct ScanScreen: View {
    let title: String
    let maxBytes: Int
    let qrOnly: Bool
    let close: () -> Void
    let onScan: (String) -> Void
    @State private var ready = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            VStack {
                if let error {
                    ErrorMessage(message: error).padding()
                } else if ready {
                    Text("将条码或二维码对准相机").padding(8)
                    BarcodeCamera(scanned: accept, qrOnly: qrOnly) {
                        error = "相机暂时不可用，请手动输入或重试。"
                    }
                } else {
                    ProgressView("正在打开相机")
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消", action: close) }
            }
            .task {
                guard DataScannerViewController.isSupported else {
                    error = "此设备不支持相机扫码，请手动输入。"
                    return
                }
                let authorized = await AVCaptureDevice.requestAccess(for: .video)
                guard !Task.isCancelled else { return }
                if !authorized {
                    error = "请在系统设置中允许 SwiftERP 使用相机，或手动输入。"
                } else if !DataScannerViewController.isAvailable {
                    error = "相机暂时不可用，请手动输入或重试。"
                } else {
                    ready = true
                }
            }
        }
    }

    private func accept(_ raw: String?) {
        let original = raw ?? ""
        let trimmed = original.trimmingCharacters(in: .whitespacesAndNewlines)
        let value = qrOnly ? original : trimmed
        if value.isEmpty || (qrOnly && value != trimmed) || value.rangeOfCharacter(from: .controlCharacters.union(.newlines)) != nil {
            error = "请扫描包含单行文本的条码或二维码。"
        } else if value.utf8.count > maxBytes {
            error = "扫码内容超过此字段的长度限制。"
        } else {
            onScan(value)
        }
    }
}

private struct BarcodeCamera: UIViewControllerRepresentable {
    let scanned: (String?) -> Void
    let qrOnly: Bool
    let unavailable: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator(scanned: scanned, unavailable: unavailable) }

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let scanner = DataScannerViewController(
            recognizedDataTypes: [.barcode(symbologies: qrOnly ? [.qr] : [
                .ean8, .ean13, .upce, .code39, .code128, .i2of5, .itf14, .qr, .dataMatrix
            ])],
            qualityLevel: .balanced,
            recognizesMultipleItems: false
        )
        let coordinator = context.coordinator
        scanner.delegate = coordinator
        Task { @MainActor [weak scanner, weak coordinator] in
            guard let scanner, scanner.delegate != nil else { return }
            do { try scanner.startScanning() }
            catch { coordinator?.fail(scanner) }
        }
        return scanner
    }

    func updateUIViewController(_ scanner: DataScannerViewController, context: Context) {}

    static func dismantleUIViewController(_ scanner: DataScannerViewController, coordinator: Coordinator) {
        scanner.delegate = nil
        scanner.stopScanning()
    }

    @MainActor
    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        let scanned: (String?) -> Void
        let unavailable: () -> Void
        private var finished = false

        init(scanned: @escaping (String?) -> Void, unavailable: @escaping () -> Void) {
            self.scanned = scanned
            self.unavailable = unavailable
        }

        func dataScanner(_ scanner: DataScannerViewController, didAdd items: [RecognizedItem], allItems: [RecognizedItem]) {
            guard !finished, case .barcode(let barcode)? = items.first else { return }
            finished = true
            scanner.stopScanning()
            var value = barcode.payloadStringValue
            // UPC-A is reported as a zero-prefixed EAN-13 by Vision.
            if barcode.observation.symbology == .ean13, let payload = value,
               payload.utf8.count == 13, payload.hasPrefix("0") {
                value = String(payload.dropFirst())
            }
            scanned(value)
        }

        func dataScanner(_ scanner: DataScannerViewController, becameUnavailableWithError error: DataScannerViewController.ScanningUnavailable) {
            fail(scanner)
        }

        func fail(_ scanner: DataScannerViewController) {
            guard !finished else { return }
            finished = true
            scanner.stopScanning()
            unavailable()
        }
    }
}
