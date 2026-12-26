import AppKit
import Combine
import Security
import UniformTypeIdentifiers

func core(_ op: String, _ address: String = "", _ key: String = "", _ port: Int = 0, _ peer: Int = 0) -> String {
    let result = HarborCall(op, address, key, Int32(port), Int32(peer))!
    defer { free(result) }
    return String(cString: result)
}

func mac(_ op: String, _ text: String = "", _ port: Int = 0) -> String {
    let result = HarborMac(op, text, Int32(port))!
    defer { free(result) }
    return String(cString: result)
}

struct Target: Decodable {
    let endpoint: String
    let address: String
    static func parse(_ text: String) -> Self? {
        guard text.utf8.count <= 4096, !text.utf8.contains(0) else { return nil }
        return try? JSONDecoder().decode(Self.self, from: Data(mac("inspect", text).utf8))
    }
}

enum ClientVault {
    static var query: [String: Any] {
        var q = KeyStore.query
        q[kSecAttrAccount as String] = "mac-client"
        return q
    }
    static func read() throws -> String? {
        var q = query
        q[kSecReturnData as String] = true
        var item: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &item)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let bytes = item as? Data, let text = String(data: bytes, encoding: .utf8)
        else { throw KeyStore.Failure.unavailable }
        return text
    }
    static func save(_ text: String?) throws {
        guard let text else {
            let result = SecItemDelete(query as CFDictionary)
            guard result == errSecSuccess || result == errSecItemNotFound else { throw KeyStore.Failure.unavailable }
            return
        }
        let fields = [kSecValueData as String: Data(text.utf8)]
        var result = SecItemUpdate(query as CFDictionary, fields as CFDictionary)
        if result == errSecItemNotFound {
            result = SecItemAdd(query.merging(fields) { _, value in value } as CFDictionary, nil)
        }
        guard result == errSecSuccess else { throw KeyStore.Failure.unavailable }
    }
}

struct Review: Identifiable {
    let id = UUID()
    let text: String
    let target: Target
}

enum Modal: Identifiable {
    case scanner, help, code(Client, NSImage)
    var id: String {
        switch self { case .scanner: return "scanner"; case .help: return "help"; case .code: return "qr" }
    }
}

struct TUNState: Decodable, Equatable {
    var phase = ""
    var interface = ""
    var problem = ""
}

@MainActor final class HarborModel: ObservableObject {
    @Published var serving = false
    @Published var stats = Stats()
    @Published var useTUN = UserDefaults.standard.bool(forKey: "useTUN") {
        didSet {
            UserDefaults.standard.set(useTUN, forKey: "useTUN")
            clearCheck()
        }
    }
    @Published private(set) var tunnel = TUNState()
    @Published var devices = [Client]()
    func reloadDevices() {
        do { devices = try KeyStore.devices() }
        catch { notice = "无法读取设备，请解锁钥匙串后重试。" }
        refresh()
    }
    @Published var target: Target?
    @Published var addresses = [Interface]()
    @Published var selected = UserDefaults.standard.string(forKey: "network") ?? ""
    @Published var serverPort = UserDefaults.standard.string(forKey: "serverPort") ?? "51820"
    @Published var proxyPort = UserDefaults.standard.string(forKey: "proxyPort") ?? "17890"
    @Published var modal: Modal?
    @Published var review: Review?
    @Published var notice: String?
    @Published var systemOn = false
    @Published var loading = false
    @Published private(set) var checkResult = "通过本地代理访问服务端测试页"
    @Published private(set) var checking = false
    private var checkID = UUID()
    private var restoreFailed = false
    private let system = SystemProxy()
    private var raw: String?
    var network: Interface? { addresses.first { $0.id == selected } }
    var local: String { "127.0.0.1:" + proxyPort }
    var connected: Bool {
        !serving && stats.running && stats.recent(0) && (!useTUN || tunnel.phase == "active")
    }
    var canChange: Bool { !stats.running && !systemOn && !loading }
    var status: String {
        if serving { return stats.running ? "服务运行中" : "服务未启动" }
        if stats.running && useTUN {
            switch tunnel.phase {
            case "authorization": return "等待管理员授权"
            case "configuring": return "正在设置系统路由"
            case "active": return connected ? "TUN 已连接" : "正在重新握手"
            default: return "正在等待握手"
            }
        }
        if stats.running { return connected ? "隧道已连接" : "正在等待握手" }
        return target == nil ? "尚未导入配置" : "未连接"
    }

    init() {
        do {
            raw = try ClientVault.read()
            target = raw.flatMap(Target.parse)
            if raw != nil && target == nil { notice = "已保存的配置无效，请重新导入。" }
        } catch { notice = "无法读取钥匙串，请解锁后再试。" }
        systemOn = system.enabled
        clearCheck()
        if systemOn { useTUN = false; notice = "上次未正常退出，请先关闭 Harbor 的系统代理以恢复网络设置。" }
        refresh()
    }

    func refresh() {
        let list = Interface.available()
        if addresses != list {
            addresses = list
            if network == nil {
                if serving && stats.running {
                    stop()
                    notice = "网络地址已改变，服务已停止。请重新导出配置。"
                }
                if serving { modal = nil }
                selected = list.first?.id ?? ""
            }
        }
        if !serving && useTUN {
            let rawState = mac("tunState")
            if let current = try? JSONDecoder().decode(TUNState.self, from: Data(rawState.utf8)) {
                if !current.problem.isEmpty {
                    stop()
                    notice = current.problem
                    return
                }
                if current != tunnel { tunnel = current }
            }
        }
        let result = serving ? core("status") : mac("status")
        guard let state = try? JSONDecoder().decode(Stats.self, from: Data(result.utf8)) else { return }
        if state.running != stats.running || state.running { stats = state }
        if !serving && !useTUN && state.running && state.uptime >= 20 && !state.recent(0) && !restoreFailed {
            if stop() { notice = "未能与服务端握手，已断开。请检查手机服务、网络和配置。" }
        }
    }

    func toggle() {
        if stats.running { stop(); return }
        guard canChange else { return }
        if serving {
            guard let result = gateway("start") else { return }
            if !result.isEmpty { notice = result; return }
        } else {
            guard let raw, target != nil else { modal = .scanner; return }
            var payload = raw
            var suffix = ""
            if let rules = ProxyPolicy.current {
                let issue = ProxyPolicy.validate(rules)
                guard issue.isEmpty else { notice = issue; return }
                guard let data = try? JSONEncoder().encode(["profile": raw, "rules": rules]) else {
                    notice = "无法读取代理规则。"; return
                }
                payload = String(decoding: data, as: UTF8.self)
                suffix = "Rules"
            }
            if useTUN {
                let result = mac("tun" + suffix, payload)
                if !result.isEmpty { notice = result; return }
                refresh()
                return
            }
            guard let port = portNumber(proxyPort) else { return }
            let result = mac("connect" + suffix, payload, port)
            guard result.isEmpty else { notice = result; return }
            proxyPort = String(port)
            UserDefaults.standard.set(proxyPort, forKey: "proxyPort")
        }
        refresh()
    }
    private func portNumber(_ value: String) -> Int? {
        guard let port = Int(value), (1024...65535).contains(port) else {
            notice = "请输入 1024 到 65535 之间的端口。"
            return nil
        }
        return port
    }
    func setSystem(_ on: Bool) {
        if on && (!connected || useTUN) { return }
        do { try system.change(enable: on, port: Int(proxyPort) ?? 17890) }
        catch { notice = error.localizedDescription }
        systemOn = system.enabled
        restoreFailed = !on && systemOn
    }
    private func clearCheck() {
        checkID = UUID()
        checkResult = useTUN ? "通过系统 DNS 和 TUN 访问服务端测试页" : "通过本地代理访问服务端测试页"
        checking = false
    }

    func check(google: Bool = false) {
        guard connected, !checking, !google || !useTUN else { return }
        checking = true
        checkResult = google ? "正在通过本地代理访问 Google…" : "正在通过隧道访问 harbor.test"
        let current = checkID
        Task {
            let start = ProcessInfo.processInfo.systemUptime
            let ok = await Task.detached(priority: .userInitiated) { mac(google ? "checkGoogle" : "check") == "ok" }.value
            guard checkID == current else { return }
            let ms = Int((ProcessInfo.processInfo.systemUptime - start) * 1000)
            if google {
                checkResult = ok ? "Google HTTPS 返回 204，耗时 \(ms) 毫秒" : "Google HTTPS 测试失败，请检查服务端外网"
            } else {
                checkResult = ok ? "测试页返回 200，耗时 \(ms) 毫秒" : "无法访问测试页，请检查服务端"
            }
            checking = false
        }
    }
    @discardableResult func stop() -> Bool {
        if systemOn { setSystem(false) }
        guard !systemOn else { return false }
        if serving { _ = core("stop") } else { _ = mac("stop") }
        stats = Stats()
        tunnel = TUNState()
        clearCheck()
        return true
    }

    func openFile() {
        let panel = NSOpenPanel()
        panel.prompt = "导入"
        panel.message = "选择 Harbor 导出的 macOS 配置或二维码图片"
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        if panel.runModal() == .OK, let url = panel.url { read(url) }
    }
    func read(_ url: URL) {
        guard canChange && url.isFileURL && modal == nil && review == nil else {
            notice = "请先停止当前服务或断开连接，再导入配置。"
            return
        }
        serving = false
        loading = true
        Task {
            let text = await Task.detached(priority: .userInitiated) { ProfileReader.read(url) }.value
            loading = false
            inspect(text)
        }
    }
    func inspect(_ text: String?) {
        guard canChange, !serving else { return }
        guard let text, let parsed = Target.parse(text) else {
            notice = "无法识别。请使用 Harbor 服务端 macOS 一行的二维码、.conf 文件或原始 YAML 文件。"
            return
        }
        review = Review(text: text, target: parsed)
    }
    func save(_ input: Review?, connect: Bool = false) {
        guard canChange, !serving else { return }
        do {
            try ClientVault.save(input?.text)
            raw = input?.text
            target = input?.target
            if connect && input != nil { toggle() }
        } catch { notice = "钥匙串无法写入，原配置已保留。" }
    }

    private func gateway(_ op: String, _ peer: Client = .mac) -> String? {
        guard serving, let network else { notice = "请连接 Wi-Fi 或以太网，选择局域网地址。"; return nil }
        guard let port = portNumber(serverPort) else { return nil }
        do {
            let secret = try KeyStore.secret()
            UserDefaults.standard.set(selected, forKey: "network")
            UserDefaults.standard.set(serverPort, forKey: "serverPort")
            return core(op, network.id, secret, port, peer.id)
        } catch { notice = "无法打开服务端钥匙串，请解锁后重试。"; return nil }
    }
    func resetKeys() {
        guard serving && canChange else { return }
        do { _ = try KeyStore.secret(reset: true); reloadDevices(); notice = "已重置服务端密钥，请重新导出全部配置。" }
        catch { notice = "无法重置密钥，请检查钥匙串。" }
    }
    func showQR(_ client: Client) {
        guard let value = gateway("qr", client) else { return }
        guard let data = Data(base64Encoded: value), let image = NSImage(data: data)
        else { notice = "无法生成二维码。"; return }
        modal = .code(client, image)
    }
    func export(_ peer: Client, native: Bool) {
        let content: String
        if serving {
            guard let data = gateway(native ? "conf" : "profile", peer) else { return }
            content = data
        } else {
            guard let raw, peer.kind == .mac && !native else { return }
            content = mac("yaml", raw)
        }
        guard content.hasPrefix(native ? "[Interface]" : "# Harbor") else { notice = "无法生成配置。"; return }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = peer.basename + (native ? ".conf" : ".yaml")
        panel.message = "文件包含私钥，仅存放在受信任的位置。"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            let dir = try FileManager.default.url(for: .itemReplacementDirectory, in: .userDomainMask,
                                                   appropriateFor: url, create: true)
            defer { try? FileManager.default.removeItem(at: dir) }
            let file = dir.appendingPathComponent("Harbor")
            try Data(content.utf8).write(to: file)
            try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
            if rename(file.path, url.path) != 0 { throw CocoaError(.fileWriteUnknown) }
        } catch { notice = "写入失败，请检查保存位置和权限。" }
    }
}
