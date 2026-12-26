import SwiftUI
import AVFoundation
import CoreImage

struct MacScanner: NSViewRepresentable {
    let complete: (String?) -> Void
    func makeNSView(context: Context) -> CameraView {
        let view = CameraView()
        view.start(complete)
        return view
    }
    func updateNSView(_ view: CameraView, context: Context) {}
    static func dismantleNSView(_ view: CameraView, coordinator: ()) { view.stop() }
}

final class CameraView: NSView, AVCaptureVideoDataOutputSampleBufferDelegate {
    private let session = AVCaptureSession()
    private let capture = DispatchQueue(label: "app.harbor.capture")
    private let analysis = DispatchQueue(label: "app.harbor.recognize", qos: .userInitiated)
    private lazy var preview = AVCaptureVideoPreviewLayer(session: session)
    private lazy var detector = CIDetector(ofType: CIDetectorTypeQRCode, context: nil,
                                            options: [CIDetectorAccuracy: CIDetectorAccuracyHigh])
    private var previous = 0.0
    private var completion: ((String?) -> Void)?
    func start(_ receive: @escaping (String?) -> Void) {
        completion = receive
        wantsLayer = true
        preview.videoGravity = .resizeAspect
        layer?.addSublayer(preview)
        AVCaptureDevice.requestAccess(for: .video) { [weak self] allowed in
            DispatchQueue.main.async {
                guard let self, self.completion != nil else { return }
                guard allowed, let camera = AVCaptureDevice.default(for: .video),
                      let input = try? AVCaptureDeviceInput(device: camera), self.session.canAddInput(input)
                else { self.finish(nil); return }
                self.session.addInput(input)
                if self.session.canSetSessionPreset(.hd1280x720) { self.session.sessionPreset = .hd1280x720 }
                let output = AVCaptureVideoDataOutput()
                output.alwaysDiscardsLateVideoFrames = true
                output.setSampleBufferDelegate(self, queue: self.analysis)
                guard self.session.canAddOutput(output) else { self.finish(nil); return }
                self.session.addOutput(output)
                self.capture.async { [session = self.session] in session.startRunning() }
            }
        }
    }
    override func layout() {
        super.layout()
        preview.frame = bounds
    }
    func stop() {
        completion = nil
        capture.async { [session] in session.stopRunning() }
    }
    private func finish(_ text: String?) {
        let callback = completion
        completion = nil
        callback?(text)
    }
    func captureOutput(_ output: AVCaptureOutput, didOutput sample: CMSampleBuffer,
                       from connection: AVCaptureConnection) {
        let now = ProcessInfo.processInfo.systemUptime
        guard now - previous > 0.15, let buffer = CMSampleBufferGetImageBuffer(sample) else { return }
        previous = now
        guard let hits = detector?.features(in: CIImage(cvPixelBuffer: buffer)), hits.count == 1,
              let code = hits.first as? CIQRCodeFeature, let text = code.messageString else { return }
        DispatchQueue.main.async { [weak self] in self?.finish(text) }
    }
}
