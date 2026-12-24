@preconcurrency import AVFoundation
import SwiftUI
import UIKit
import Vision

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

private enum ScanMode: String {
    case target = "准星扫描"
    case select = "点选条码"
}

private struct ScanHit: Identifiable, Equatable {
    let value: String
    let position: CGPoint
    let id: String
}

private struct ScanScreen: View {
    let title: String
    let maxBytes: Int
    let qrOnly: Bool
    let close: () -> Void
    let onScan: (String) -> Void
    @Environment(\.scenePhase) private var scene
    @State private var authorized = false
    @State private var ready = false
    @State private var hasTorch = false
    @State private var torch = false
    @State private var mode = ScanMode.target
    @State private var hits: [ScanHit] = []
    @State private var error: String?
    @State private var rejected: String?
    @State private var finished = false
    @State private var frozen = false

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Button("取消", action: close).buttonStyle(SwiftAction())
                Text(title).font(.headline).foregroundStyle(.white).frame(maxWidth: .infinity)
                    .accessibilityAddTraits(.isHeader)
                if frozen {
                    Button("重新扫描") { frozen = false }
                        .buttonStyle(SwiftAction())
                } else if hasTorch {
                    Button { torch.toggle() } label: {
                        Image(systemName: torch ? "flashlight.on.fill" : "flashlight.off.fill")
                    }
                    .accessibilityLabel(torch ? "关闭手电筒" : "打开手电筒")
                    .buttonStyle(SwiftAction()).disabled(!ready)
                }
            }
            .padding(.horizontal, 14).padding(.vertical, 8)
            GeometryReader { geometry in
                ZStack {
                    if authorized && scene == .active {
                        BarcodeCamera(qrOnly: qrOnly, mode: mode, torch: torch,
                            paused: frozen,
                            readiness: { ready = $0; hasTorch = $1 },
                            torchFailed: { torch = false; error = "手电筒暂时不可用。" },
                            unavailable: { ready = false; hits = []; error = "相机暂时不可用，请返回后重试。" },
                            detected: handle)
                    }
                    if mode == .target && ready {
                        ScannerReticle().accessibilityHidden(true)
                    }
                    if mode == .select {
                        ForEach(Array(hits.enumerated()), id: \.element.id) { index, hit in
                            Button { accept(hit.value) } label: {
                                Image(systemName: "chevron.right").font(.caption2.bold()).foregroundStyle(.white)
                                    .frame(width: 26, height: 26)
                                    .background(Color(red: 0.08, green: 0.39, blue: 0.88), in: Circle())
                                    .overlay { Circle().strokeBorder(.white, lineWidth: 2) }
                                    .frame(width: 44, height: 44)
                                    .contentShape(.circle)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("选择已识别条码 \(index + 1)")
                            .position(x: clamped(hit.position.x, length: geometry.size.width),
                                      y: clamped(hit.position.y, length: geometry.size.height))
                        }
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .clipped()
            }
            VStack(spacing: 8) {
                ErrorMessage(message: error)
                Text(hint).font(.subheadline.weight(.medium)).foregroundStyle(.white)
                    .multilineTextAlignment(.center)
                Picker("扫码模式", selection: $mode) {
                    Text(ScanMode.target.rawValue).tag(ScanMode.target)
                    Text(ScanMode.select.rawValue).tag(ScanMode.select)
                }
                .pickerStyle(.segmented).colorScheme(.dark)
            }
            .padding(14)
        }
        .background(Color.black.ignoresSafeArea())
        .onChange(of: mode) { _, _ in hits = []; rejected = nil; frozen = false; if authorized { error = nil } }
        .onChange(of: scene) { _, phase in
            if phase != .active { ready = false; torch = false; hits = []; rejected = nil; frozen = false }
        }
        .task {
            let granted = await AVCaptureDevice.requestAccess(for: .video)
            guard !Task.isCancelled else { return }
            authorized = granted
            if !granted { error = "请在系统设置中允许 SwiftERP 使用相机，或手动输入。" }
        }
    }

    private var hint: String {
        if !ready { return error == nil ? "正在打开相机…" : "" }
        if mode == .target { return "将准星对准要扫描的条码或二维码" }
        return hits.isEmpty ? "将条码或二维码置于取景区" : "轻点条码上的圆点进行选择"
    }

    private func clamped(_ value: CGFloat, length: CGFloat) -> CGFloat {
        guard length >= 44 else { return length / 2 }
        return min(max(22, value * length), length - 22)
    }

    private func handle(_ reportedMode: ScanMode, _ values: [ScanHit]) {
        guard reportedMode == mode && !finished else { return }
        if mode == .select {
            hits = values
            if !values.isEmpty { frozen = true }
        } else if let target = values.first?.value {
            if rejected != target { accept(target) }
        } else {
            rejected = nil
        }
    }

    private func accept(_ raw: String) {
        guard !finished else { return }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let value = qrOnly ? raw : trimmed
        if value.isEmpty || (qrOnly && value != trimmed) || value.rangeOfCharacter(from: .controlCharacters.union(.newlines)) != nil {
            rejected = raw
            error = "请扫描包含单行文本的条码或二维码。"
        } else if value.utf8.count > maxBytes {
            rejected = raw
            error = "扫码内容超过此字段的长度限制。"
        } else {
            finished = true
            onScan(value)
        }
    }
}

private struct ScannerReticle: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var sweep: CGFloat = 0

    var body: some View {
        GeometryReader { geometry in
            let width = min(geometry.size.width * 0.76, 360)
            let height = min(width * 0.68, geometry.size.height * 0.76)
            ZStack {
                RoundedRectangle(cornerRadius: 14)
                    .stroke(.white.opacity(0.7), lineWidth: 1)
                if !reduceMotion {
                    Capsule()
                        .fill(.cyan.opacity(0.9))
                        .frame(width: width * 0.86, height: 2)
                        .shadow(color: .cyan.opacity(0.7), radius: 5)
                        .offset(y: -height / 2 + 10 + sweep * (height - 20))
                }
                Image(systemName: "plus")
                    .font(.title3.weight(.semibold))
                    .foregroundStyle(.white)
                    .shadow(color: .black, radius: 2)
            }
            .frame(width: width, height: height)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.easeInOut(duration: 1.5).repeatForever(autoreverses: true)) { sweep = 1 }
        }
    }
}

private struct BarcodeCamera: UIViewControllerRepresentable {
    let qrOnly: Bool
    let mode: ScanMode
    let torch: Bool
    let paused: Bool
    let readiness: (Bool, Bool) -> Void
    let torchFailed: () -> Void
    let unavailable: () -> Void
    let detected: (ScanMode, [ScanHit]) -> Void

    func makeUIViewController(context: Context) -> CameraController {
        CameraController(configuration: self)
    }

    func updateUIViewController(_ controller: CameraController, context: Context) {
        controller.update(configuration: self)
    }

    static func dismantleUIViewController(_ controller: CameraController, coordinator: ()) {
        controller.stop()
    }
}

@MainActor
private final class CameraController: UIViewController, @preconcurrency AVCaptureMetadataOutputObjectsDelegate {
    // Start/stop are serialized off the main thread. Device and preview configuration stay on the main actor.
    private final class Capture: @unchecked Sendable {
        let session = AVCaptureSession()
        let queue = DispatchQueue(label: "com.swifterp.camera.session")
    }

    private let capture = Capture()
    private let output = AVCaptureMetadataOutput()
    private let video = AVCaptureVideoDataOutput()
    private var frames: BarcodeFrames?
    private let preview = AVCaptureVideoPreviewLayer()
    private var configuration: BarcodeCamera
    private var device: AVCaptureDevice?
    private var observers: [NSObjectProtocol] = []
    private var rotation: AVCaptureDevice.RotationCoordinator?
    private var rotationObservation: NSKeyValueObservation?
    private var expiry: Task<Void, Never>?
    private var stopped = false
    private var illuminated = false
    private var scanning = false
    private var frozen = false

    init(configuration: BarcodeCamera) {
        self.configuration = configuration
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { return nil }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        preview.videoGravity = .resizeAspectFill
        view.layer.addSublayer(preview)
        guard let device = AVCaptureDevice.default(.builtInWideAngleCamera, for: .video, position: .back),
            let input = try? AVCaptureDeviceInput(device: device) else {
            notifyUnavailable()
            return
        }
        let session = capture.session
        session.beginConfiguration()
        guard session.canAddInput(input) else {
            session.commitConfiguration()
            notifyUnavailable()
            return
        }
        session.addInput(input)
        if session.canSetSessionPreset(.high) { session.sessionPreset = .high }
        guard session.canAddOutput(output) else {
            session.commitConfiguration()
            notifyUnavailable()
            return
        }
        session.addOutput(output)
        guard session.canAddOutput(video) else {
            session.commitConfiguration()
            notifyUnavailable()
            return
        }
        session.addOutput(video)
        let frames = BarcodeFrames(qrOnly: configuration.qrOnly) { [weak self] hits in self?.showFrameCodes(hits) }
        self.frames = frames
        video.alwaysDiscardsLateVideoFrames = true
        video.setSampleBufferDelegate(frames, queue: frames.queue)
        if let connection = video.connection(with: .video), connection.isVideoRotationAngleSupported(0) {
            connection.videoRotationAngle = 0
        }
        updateOutputs()
        let allowed: [AVMetadataObject.ObjectType] = configuration.qrOnly ? [.qr] : [
            .ean8, .ean13, .upce, .code39, .code128, .interleaved2of5, .itf14, .qr, .dataMatrix,
        ]
        output.metadataObjectTypes = allowed.filter { output.availableMetadataObjectTypes.contains($0) }
        output.setMetadataObjectsDelegate(self, queue: .main)
        session.commitConfiguration()
        self.device = device
        if device.isFocusModeSupported(.continuousAutoFocus) {
            do {
                try device.lockForConfiguration()
                device.focusMode = .continuousAutoFocus
                device.unlockForConfiguration()
            } catch {
                // Keep the device's current focus mode if it cannot be configured.
            }
        }
        preview.session = session
        let rotation = AVCaptureDevice.RotationCoordinator(device: device, previewLayer: preview)
        self.rotation = rotation
        rotationObservation = rotation.observe(\.videoRotationAngleForHorizonLevelPreview, options: [.initial, .new]) { [weak self] _, _ in
            Task { @MainActor [weak self] in self?.layoutPreview() }
        }
        observe(AVCaptureSession.didStartRunningNotification) { camera in
            camera.scanning = true
            camera.configuration.readiness(true, camera.device?.hasTorch == true)
        }
        observe(AVCaptureSession.wasInterruptedNotification) { camera in
            camera.scanning = false
            camera.configuration.detected(camera.configuration.mode, [])
            camera.configuration.readiness(false, camera.device?.hasTorch == true)
        }
        observe(AVCaptureSession.interruptionEndedNotification) { camera in
            camera.scanning = camera.capture.session.isRunning
            camera.configuration.readiness(camera.scanning, camera.device?.hasTorch == true)
        }
        observe(AVCaptureSession.runtimeErrorNotification) { camera in camera.notifyUnavailable() }
        capture.queue.async { [capture] in capture.session.startRunning() }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        layoutPreview()
    }

    private func layoutPreview() {
        guard !stopped, !view.bounds.isEmpty else { return }
        preview.frame = view.bounds
        if let angle = rotation?.videoRotationAngleForHorizonLevelPreview,
            let connection = preview.connection, connection.isVideoRotationAngleSupported(angle) {
            connection.videoRotationAngle = angle
        }
        updateRegion()
    }

    func update(configuration: BarcodeCamera) {
        let modeChanged = self.configuration.mode != configuration.mode
        let pauseChanged = self.configuration.paused != configuration.paused
        self.configuration = configuration
        if modeChanged {
            expiry?.cancel()
            unfreezePreview()
            updateOutputs()
            updateRegion()
        }
        if pauseChanged {
            if configuration.paused { freezePreview() } else { unfreezePreview() }
        }
        guard scanning, illuminated != configuration.torch else { return }
        if !setTorch(configuration.torch) {
            Task { @MainActor [weak self] in
                guard let self, !stopped else { return }
                self.configuration.torchFailed()
            }
        }
    }

    private func updateOutputs() {
        let selecting = configuration.mode == .select
        output.connection(with: .metadata)?.isEnabled = !selecting
        video.connection(with: .video)?.isEnabled = selecting && !frozen
    }

    private func updateRegion() {
        guard configuration.mode == .target, device != nil, preview.connection != nil, !preview.bounds.isEmpty else { return }
        let frame = preview.bounds.insetBy(dx: preview.bounds.width * 0.10, dy: preview.bounds.height * 0.21)
        output.rectOfInterest = preview.metadataOutputRectConverted(fromLayerRect: frame)
    }

    private func observe(_ name: Notification.Name, action: @escaping @MainActor @Sendable (CameraController) -> Void) {
        let observation = NotificationCenter.default.addObserver(forName: name, object: capture.session, queue: .main) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self, !stopped else { return }
                action(self)
            }
        }
        observers.append(observation)
    }

    private func notifyUnavailable() {
        Task { @MainActor [weak self] in
            guard let self, !stopped else { return }
            configuration.unavailable()
            stop()
        }
    }

    @discardableResult
    private func setTorch(_ enabled: Bool) -> Bool {
        guard let device, device.hasTorch, !enabled || device.isTorchAvailable else { return false }
        do {
            try device.lockForConfiguration()
            defer { device.unlockForConfiguration() }
            device.torchMode = enabled ? .on : .off
            illuminated = enabled
            return true
        } catch {
            return false
        }
    }

    func stop() {
        guard !stopped else { return }
        stopped = true
        expiry?.cancel()
        if illuminated { setTorch(false) }
        rotationObservation?.invalidate()
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        output.setMetadataObjectsDelegate(nil, queue: nil)
        video.setSampleBufferDelegate(nil, queue: nil)
        capture.queue.async { [capture] in
            if capture.session.isRunning { capture.session.stopRunning() }
        }
    }

    func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject], from connection: AVCaptureConnection) {
        guard scanning, !stopped, configuration.mode == .target, preview.bounds.width > 0, preview.bounds.height > 0 else { return }
        let center = CGPoint(x: preview.bounds.midX, y: preview.bounds.midY)
        let hits = metadataObjects.compactMap { object -> ScanHit? in
            guard let barcode = preview.transformedMetadataObject(for: object) as? AVMetadataMachineReadableCodeObject,
                let raw = barcode.stringValue, !raw.isEmpty, contains(center, barcode: barcode) else { return nil }
            let value = barcodeText(raw, ean13: barcode.type == .ean13)
            return hit(value: value, in: barcode.bounds)
        }
        let selected = hits.min { distance($0.position) < distance($1.position) }
        publish(selected.map { [$0] } ?? [], mode: .target)
    }

    private func showFrameCodes(_ codes: [FrameCode]) {
        guard scanning, !stopped, !frozen, configuration.mode == .select, preview.bounds.width > 0, preview.bounds.height > 0 else { return }
        var seen = Set<String>()
        let hits = codes.compactMap { code -> ScanHit? in
            let bounds = preview.layerRectConverted(fromMetadataOutputRect: code.bounds)
            guard preview.bounds.contains(CGPoint(x: bounds.midX, y: bounds.midY)), seen.insert(code.value).inserted else { return nil }
            return hit(value: code.value, in: bounds)
        }
        // Stop the preview after the first complete multi-code result so the markers stay aligned.
        if !hits.isEmpty {
            freezePreview()
            publish(hits, mode: .select)
        }
    }

    private func freezePreview() {
        guard !stopped, !frozen else { return }
        frozen = true
        scanning = false
        video.connection(with: .video)?.isEnabled = false
        preview.connection?.isEnabled = false
    }

    private func unfreezePreview() {
        guard !stopped else { return }
        frozen = false
        preview.connection?.isEnabled = true
        updateOutputs()
        scanning = capture.session.isRunning
    }

    private func hit(value: String, in bounds: CGRect) -> ScanHit {
        let position = CGPoint(x: bounds.midX / preview.bounds.width, y: bounds.midY / preview.bounds.height)
        return ScanHit(value: value, position: position, id: value)
    }

    private func publish(_ hits: [ScanHit], mode: ScanMode) {
        configuration.detected(mode, hits)
        expiry?.cancel()
        guard !hits.isEmpty, mode == .target else { return }
        expiry = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled, let self, !stopped else { return }
            configuration.detected(mode, [])
        }
    }

    private func distance(_ point: CGPoint) -> CGFloat {
        let dx = point.x - 0.5
        let dy = point.y - 0.5
        return dx * dx + dy * dy
    }

    private func contains(_ point: CGPoint, barcode: AVMetadataMachineReadableCodeObject) -> Bool {
        let corners = barcode.corners
        // Linear results can have zero-height bounds when the decoder reports a scanline.
        guard corners.count >= 3, barcode.bounds.height > 2, barcode.bounds.width > 2,
            let first = corners.first else { return barcode.bounds.insetBy(dx: -2, dy: -2).contains(point) }
        let polygon = UIBezierPath()
        polygon.move(to: first)
        for corner in corners.dropFirst() { polygon.addLine(to: corner) }
        polygon.close()
        return polygon.contains(point)
    }
}


// AVFoundation's metadata output can report only one linear barcode per callback.
// In selection mode Vision examines each sampled frame for all supported codes.
private final class BarcodeFrames: NSObject, AVCaptureVideoDataOutputSampleBufferDelegate, @unchecked Sendable {
    let queue = DispatchQueue(label: "com.swifterp.camera.barcodes", qos: .userInitiated)
    private let request = VNDetectBarcodesRequest()
    private let detected: @MainActor @Sendable ([FrameCode]) -> Void
    private var lastFrame: TimeInterval = 0

    init(qrOnly: Bool, detected: @escaping @MainActor @Sendable ([FrameCode]) -> Void) {
        self.detected = detected
        super.init()
        let desired: [VNBarcodeSymbology] = qrOnly ? [.qr] : [
            .ean8, .ean13, .upce, .code39, .code128, .i2of5, .itf14, .qr, .dataMatrix
        ]
        if let supported = try? request.supportedSymbologies() {
            request.symbologies = desired.filter { supported.contains($0) }
        }
    }

    func captureOutput(_ output: AVCaptureOutput, didOutput sampleBuffer: CMSampleBuffer, from connection: AVCaptureConnection) {
        let now = ProcessInfo.processInfo.systemUptime
        guard now - lastFrame >= 0.08 else { return }
        lastFrame = now
        let frame = VNImageRequestHandler(cmSampleBuffer: sampleBuffer, orientation: .up)
        guard (try? frame.perform([request])) != nil else { return }
        let codes = (request.results ?? []).compactMap { observation -> FrameCode? in
            guard let value = observation.payloadStringValue, !value.isEmpty else { return nil }
            let rect = observation.boundingBox
            // Vision uses a bottom-left origin. Camera metadata uses top-left on the unrotated frame.
            let bounds = CGRect(x: rect.minX, y: 1 - rect.maxY, width: rect.width, height: rect.height)
            return FrameCode(value: barcodeText(value, ean13: observation.symbology == .ean13), bounds: bounds)
        }
        if !codes.isEmpty {
            Task { @MainActor [detected] in detected(codes) }
        }
    }
}

private struct FrameCode: Sendable {
    let value: String
    let bounds: CGRect
}

private func barcodeText(_ raw: String, ean13: Bool) -> String {
    // UPC-A is typically reported as an EAN-13 value with a leading zero.
    ean13 && raw.utf8.count == 13 && raw.hasPrefix("0") ? String(raw.dropFirst()) : raw
}
