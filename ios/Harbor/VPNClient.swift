import Combine
import Foundation
import NetworkExtension

@MainActor
final class VPNClient: ObservableObject {
    @Published var mode = UserDefaults.standard.bool(forKey: "clientMode") {
        didSet { UserDefaults.standard.set(mode, forKey: "clientMode") }
    }
    @Published var profile = Profile.load().flatMap(Profile.inspect)
    @Published var pending: String?
    @Published var message: String?
    @Published var stats = Stats()
    @Published var status: NEVPNStatus = .disconnected
    @Published var busy = false

    private var manager: NETunnelProviderManager?
    private var polling = false
    private var providerID: String { (Bundle.main.bundleIdentifier ?? "app.harbor.vpn") + ".tunnel" }
    var active: Bool { busy || (status != .disconnected && status != .invalid) }
    var label: String {
        if !active { return profile == nil ? "尚未导入配置" : "VPN 未连接" }
        if status == .disconnecting { return "正在断开" }
        return status == .connected && stats.recent(0) ? "VPN 已连接" : "等待握手"
    }

    init() {
        #if !targetEnvironment(simulator)
        Task {
            if let found = try? await lookup(), !busy {
                manager = found
                refresh()
            }
        }
        #endif
    }

    private func lookup() async throws -> NETunnelProviderManager? {
        try await NETunnelProviderManager.loadAllFromPreferences().first {
            ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier == providerID
        }
    }

    func refresh() {
        guard let session = manager?.connection as? NETunnelProviderSession else { return }
        let previous = status
        status = session.status
        if active { mode = true }
        if !active {
            if previous == .connected || previous == .connecting {
                message = "VPN 已断开，请检查服务端是否运行、两台设备能否互访。"
            }
            if stats.running { stats = Stats() }
            return
        }
        guard status == .connected, !polling else { return }
        polling = true
        do {
            try session.sendProviderMessage(Data("status".utf8)) { [weak self] data in
                Task { @MainActor in
                    guard let self else { return }
                    self.polling = false
                    if self.status == .connected, let data,
                       let state = try? JSONDecoder().decode(Stats.self, from: data) {
                        self.stats = state
                    }
                }
            }
        } catch { polling = false }
    }

    func toggle() {
        guard !busy else { return }
        if active {
            manager?.connection.stopVPNTunnel()
            status = .disconnecting
            return
        }
        guard let profile else { return }
        #if targetEnvironment(simulator)
        message = "iOS 模拟器不支持系统 VPN。请在已签名的 iPhone 上连接。"
        #else
        busy = true
        Task {
            defer { busy = false }
            do {
                let provider = try await lookup() ?? NETunnelProviderManager()
                let config = NETunnelProviderProtocol()
                config.providerBundleIdentifier = providerID
                config.serverAddress = profile.endpoint
                if let rules = ProxyPolicy.current {
                    let issue = ProxyPolicy.validate(rules)
                    guard issue.isEmpty else { message = issue; return }
                    config.providerConfiguration = ["proxyRules": rules]
                }
                provider.protocolConfiguration = config
                provider.localizedDescription = "Harbor"
                provider.isEnabled = true
                try await provider.saveToPreferences()
                try await provider.loadFromPreferences()
                manager = provider
                try provider.connection.startVPNTunnel()
                status = .connecting
            } catch { message = "无法启动 VPN，请检查系统授权、签名和网络扩展权限。" }
        }
        #endif
    }

    func read(_ url: URL) {
        Task {
            let text = await Task.detached(priority: .userInitiated) {
                ProfileReader.read(url)
            }.value
            guard mode, !active else { return }
            guard let text else {
                message = "无法识别，请选择清晰的配置二维码图片或 .conf 文件。"
                return
            }
            review(text)
        }
    }

    func review(_ text: String) {
        guard mode, !active else { return }
        guard Profile.inspect(text) != nil else {
            message = "请使用 Harbor 导出的移动端二维码或 .conf 文件。"
            return
        }
        pending = text
    }

    func save(_ text: String?, connect: Bool = false) {
        guard mode, !active else { return }
        guard Profile.store(text) else { message = "无法更新钥匙串，请检查签名和设备解锁状态。"; return }
        profile = text.flatMap(Profile.inspect)
        if text == nil, let existing = manager {
            manager = nil
            Task { try? await existing.removeFromPreferences() }
        }
        if connect, profile != nil { toggle() }
    }
}
