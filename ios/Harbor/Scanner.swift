import AVFoundation
import CoreImage
import ImageIO
import SwiftUI

enum ProfileReader {
    static func read(_ url: URL) -> String? {
        let access = url.startAccessingSecurityScopedResource()
        defer { if access { url.stopAccessingSecurityScopedResource() } }
        guard let file = try? FileHandle(forReadingFrom: url) else { return nil }
        defer { try? file.close() }
        if let data = try? file.read(upToCount: 4097), data.count <= 4096,
           let text = String(data: data, encoding: .utf8) {
            if text.contains("[Interface]") { return text }
            #if os(macOS)
            if text.contains("# Harbor") { return text }
            #endif
        }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: 1800
        ]
        guard let source = CGImageSourceCreateWithURL(url as CFURL, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else {
            return nil
        }
        let context = CIContext(options: [.useSoftwareRenderer: true])
        let detector = CIDetector(ofType: CIDetectorTypeQRCode, context: context,
                                  options: [CIDetectorAccuracy: CIDetectorAccuracyHigh])
        guard let codes = detector?.features(in: CIImage(cgImage: image)),
              codes.count == 1, let qr = codes.first as? CIQRCodeFeature else { return nil }
        return qr.messageString
    }
}

#if os(iOS)
struct Scanner: UIViewControllerRepresentable {
    let onResult: (String?) -> Void
    func makeUIViewController(context: Context) -> Camera {
        let camera = Camera()
        camera.result = onResult
        return camera
    }
    func updateUIViewController(_ controller: Camera, context: Context) {}

    final class Camera: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
        var result: ((String?) -> Void)?
        private let session = AVCaptureSession()
        private let queue = DispatchQueue(label: "app.harbor.scanner")
        private lazy var preview = AVCaptureVideoPreviewLayer(session: session)

        override func viewDidLoad() {
            super.viewDidLoad()
            preview.videoGravity = .resizeAspectFill
            view.layer.addSublayer(preview)
            AVCaptureDevice.requestAccess(for: .video) { [weak self] granted in
                DispatchQueue.main.async {
                    guard let self, self.result != nil else { return }
                    guard granted, let device = AVCaptureDevice.default(for: .video),
                          let input = try? AVCaptureDeviceInput(device: device),
                          self.session.canAddInput(input) else { self.result?(nil); return }
                    self.session.addInput(input)
                    let output = AVCaptureMetadataOutput()
                    guard self.session.canAddOutput(output) else { self.result?(nil); return }
                    self.session.addOutput(output)
                    output.setMetadataObjectsDelegate(self, queue: .main)
                    output.metadataObjectTypes = [.qr]
                    self.queue.async { [session = self.session] in session.startRunning() }
                }
            }
        }
        override func viewDidLayoutSubviews() {
            super.viewDidLayoutSubviews()
            preview.frame = view.bounds
        }
        override func viewDidDisappear(_ animated: Bool) {
            super.viewDidDisappear(animated)
            result = nil
            queue.async { [session] in session.stopRunning() }
        }
        func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject],
                            from connection: AVCaptureConnection) {
            guard let qr = metadataObjects.first as? AVMetadataMachineReadableCodeObject,
                  let text = qr.stringValue else { return }
            result?(text)
            result = nil
        }
    }
}
#endif
