import Combine
import SwiftUI
import Foundation
import Security
#if os(iOS)
import UIKit
#endif

struct Interface: Identifiable, Equatable {
    let name: String
    let ip: String
    let bits: Int
    var id: String { "\(ip)/\(bits)" }
    var title: String {
        if name == "lo0" { return "模拟器本机" }
        return name.hasPrefix("bridge") || name.hasPrefix("ap") ? "个人热点" : "Wi-Fi"
    }

    static func available() -> [Interface] {
        var list: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&list) == 0, let first = list else { return [] }
        defer { freeifaddrs(first) }
        var result = [Interface]()
        for entry in sequence(first: first, next: { $0.pointee.ifa_next }) {
            let item = entry.pointee
            let name = String(cString: item.ifa_name)
            guard name.hasPrefix("en") || name.hasPrefix("bridge") || name.hasPrefix("ap"),
                  item.ifa_flags & UInt32(IFF_UP) != 0,
                  let addr = item.ifa_addr, addr.pointee.sa_family == AF_INET,
                  let mask = item.ifa_netmask else { continue }
            let ip = addr.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { $0.pointee.sin_addr }
            let bits = mask.withMemoryRebound(to: sockaddr_in.self, capacity: 1) {
                $0.pointee.sin_addr.s_addr.nonzeroBitCount
            }
            let number = UInt32(bigEndian: ip.s_addr)
            guard number >> 24 == 10 || number >> 20 == 0xac1 || number >> 16 == 0xc0a8 else { continue }
            let host = String(cString: inet_ntoa(ip))
            result.append(Interface(name: name, ip: host, bits: bits))
        }
        #if targetEnvironment(simulator)
        result.append(Interface(name: "lo0", ip: "127.0.0.1", bits: 8))
        #endif
        return result.sorted { $0.name < $1.name }
    }
}

// Match the persistent peer indices used by the WireGuard core.
enum Platform: Int, CaseIterable {
    case mac, windows, android, ios
    var title: String { ["macOS", "Windows", "Android", "iOS"][rawValue] }
    var app: String { ["Clash Verge", "Mihomo", "Clash Meta", "WireGuard"][rawValue] }
    var icon: String { ["apple.logo", "square.grid.2x2.fill", "smartphone", "iphone"][rawValue] }
}

struct Client: Decodable, Identifiable, Equatable {
    let id: Int
    let name: String
    static let mac = Client(id: 0, name: "")
    var kind: Platform { Platform(rawValue: id % Platform.allCases.count)! }
    var number: Int { id / Platform.allCases.count + 1 }
    var platform: String { kind.title + (number > 1 ? " \(number)" : "") }
    var title: String { name.isEmpty ? platform : name }
    var app: String { kind.app }
    var icon: String { kind.icon }
    var detail: String {
        (name.isEmpty ? (kind == .windows ? "" : "Harbor / ") : kind.title + " · ") + app
    }
    var basename: String { "Harbor-" + platform.replacingOccurrences(of: " ", with: "-") }
    var filename: String { basename + (kind == .ios ? ".conf" : ".yaml") }
}

struct DeviceEdit: Identifiable {
    let id = UUID()
    var device: Client?
}

struct DeviceEditor: View {
    let edit: DeviceEdit
    let reload: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var kind = Platform.mac
    @State private var confirm: String?
    @State private var problem = ""

    private func save(_ action: String) {
        do {
            let encoded = Data(name.utf8).base64EncodedString()
            let value = core(action, encoded, try KeyStore.secret(), 0, edit.device?.id ?? kind.rawValue)
            guard value.hasPrefix("harbor-v2.") else {
                problem = value.isEmpty ? "设备配置无效" : value
                return
            }
            try KeyStore.replace(value)
            let result = core("syncDevices", "", value)
            reload()
            if result.isEmpty { dismiss() } else { problem = result }
        } catch { problem = "无法保存到钥匙串，请解锁后重试。" }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            Text(edit.device == nil ? "添加设备" : "管理设备").font(.title2.bold())
            if let device = edit.device {
                Label("\(device.platform)   ·   10.66.0.\(device.id + 2)", systemImage: device.icon)
            } else {
                Picker("平台", selection: $kind) {
                    ForEach(Platform.allCases, id: \.self) { Text($0.title).tag($0) }
                }.pickerStyle(.segmented)
            }
            TextField("设备名称（可选）", text: $name).textFieldStyle(.roundedBorder)
            Text(edit.device == nil ? "每台设备使用独立的密钥和隧道地址。" : "重命名后，原有配置仍可用。")
                .font(.callout).foregroundStyle(.secondary)
            if edit.device != nil {
                HStack {
                    Button("更换密钥") { confirm = "rotate" }
                    Spacer()
                    Button("移除设备", role: .destructive) { confirm = "revoke" }
                }
            }
            if !problem.isEmpty { Text(problem).foregroundStyle(.red).font(.callout) }
            HStack {
                Button("取消", role: .cancel) { dismiss() }
                Spacer()
                Button(edit.device == nil ? "添加" : "保存") { save(edit.device == nil ? "add" : "rename") }
                    .buttonStyle(.borderedProminent)
            }
        }
        .padding(24)
        #if os(macOS)
        .frame(width: 390)
        #endif
        .onAppear { name = edit.device?.name ?? "" }
        .alert(confirm == "rotate" ? "更换设备密钥？" : "移除设备？",
               isPresented: Binding(get: { confirm != nil }, set: { if !$0 { confirm = nil } }),
               presenting: confirm) { action in
            Button(action == "rotate" ? "更换密钥" : "移除", role: .destructive) { save(action) }
            Button("取消", role: .cancel) {}
        } message: { action in
            Text((edit.device?.title ?? "") + " 的旧配置会立即失效。" + (action == "rotate" ? "请重新导出。" : "") + "其他设备不受影响。")
        }
    }
}

struct Stats: Decodable {
    var running = false
    var uptime = 0
    var sent: Int64 = 0
    var received: Int64 = 0
    var activePeers = [Bool]()
    var connectedDevices = 0
    var time: String { String(format: "%02d:%02d:%02d", uptime / 3600, uptime / 60 % 60, uptime % 60) }
    func recent(_ i: Int) -> Bool {
        activePeers.indices.contains(i) && activePeers[i]
    }
}

enum KeyStore {
    #if os(macOS)
    static let service = "app.harbor.mac"
    #else
    static let service = "app.harbor.vpn"
    #endif
    static let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: service,
        kSecAttrAccount as String: "wireguard-v1"
    ]
    enum Failure: Error { case unavailable }

    static func devices() throws -> [Client] {
        let list = core("devices", "", try secret())
        guard let data = Data(base64Encoded: list) else { throw Failure.unavailable }
        return try JSONDecoder().decode([Client].self, from: data).sorted {
            ($0.kind.rawValue, $0.id) < ($1.kind.rawValue, $1.id)
        }
    }

    static func replace(_ value: String) throws {
        let fields = [kSecValueData as String: Data(value.utf8)]
        guard SecItemUpdate(query as CFDictionary, fields as CFDictionary) == errSecSuccess
        else { throw Failure.unavailable }
    }

    static func secret(reset: Bool = false) throws -> String {
        var search = query
        search[kSecReturnData as String] = true
        var item: CFTypeRef?
        let status = SecItemCopyMatching(search as CFDictionary, &item)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw Failure.unavailable }
        let value: String
        if status == errSecSuccess && !reset {
            guard let bytes = item as? Data, let previous = String(data: bytes, encoding: .utf8)
            else { throw Failure.unavailable }
            value = core("upgrade", "", previous)
            guard !value.isEmpty else { throw Failure.unavailable }
            if value == previous { return value }
        } else {
            value = core("generate")
        }
        let fields: [String: Any] = [
            kSecValueData as String: Data(value.utf8),
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        ]
        let result = status == errSecSuccess
            ? SecItemUpdate(query as CFDictionary, fields as CFDictionary)
            : SecItemAdd(query.merging(fields) { _, b in b } as CFDictionary, nil)
        guard result == errSecSuccess else { throw Failure.unavailable }
        return value
    }
}

#if os(iOS)
struct ShareFile: Identifiable {
    let url: URL
    var id: URL { url }
}

final class Engine: ObservableObject {
    @Published var devices = [Client]()
    func reloadDevices() {
        do { devices = try KeyStore.devices() }
        catch { message = "无法读取设备，请解锁钥匙串后重试。" }
        clearExport()
        refresh()
    }
    @Published var stats = Stats()
    @Published var interfaces = [Interface]()
    @Published var selection = UserDefaults.standard.string(forKey: "interface") ?? "" {
        didSet { UserDefaults.standard.set(selection, forKey: "interface") }
    }
    @Published var port = UserDefaults.standard.integer(forKey: "port") {
        didSet { UserDefaults.standard.set(port, forKey: "port") }
    }
    @Published var message: String?
    @Published var share: ShareFile?
    @Published var qrImage: UIImage?
    private let cache = FileManager.default.temporaryDirectory.appendingPathComponent("HarborExport")
    var current: Interface? { interfaces.first { $0.id == selection } }

    init() {
        if !(1024...65535).contains(port) { port = 51820 }
        reloadDevices()
    }

    func refresh() {
        let options = Interface.available()
        if options != interfaces {
            interfaces = options
            if current == nil {
                qrImage = nil
                if stats.running {
                    stop()
                    message = "网络地址已改变，服务已停止。请重新导出配置。"
                }
                selection = options.first?.id ?? ""
            }
        }
        stats = (try? JSONDecoder().decode(Stats.self, from: Data(core("status").utf8))) ?? Stats()
    }

    func stop() {
        _ = core("stop")
        UIApplication.shared.isIdleTimerDisabled = false
        stats = Stats()
    }

    func toggle() {
        if stats.running { stop(); return }
        guard let response = run("start") else { return }
        if !response.isEmpty { message = response; return }
        UIApplication.shared.isIdleTimerDisabled = true
        refresh()
    }

    private func run(_ op: String, peer: Int = 0) -> String? {
        guard let current else {
            message = "请连接 Wi-Fi 或打开个人热点，等客户端加入后重试。"
            return nil
        }
        do { return core(op, current.id, try KeyStore.secret(), port, peer) }
        catch { message = "无法访问钥匙串，请解锁设备后重试。"; return nil }
    }

    func reset() {
        guard !stats.running else { return }
        do {
            _ = try KeyStore.secret(reset: true)
            reloadDevices()
            message = "已重置密钥，请为各台设备重新导出配置。"
        } catch { message = "无法重置密钥，请解锁设备后重试。" }
    }

    func clearExport() { try? FileManager.default.removeItem(at: cache) }

    func showQR(_ device: Client) {
        guard let encoded = run("qr", peer: device.id) else { return }
        guard let data = Data(base64Encoded: encoded), let image = UIImage(data: data) else {
            message = "无法生成二维码，请导出配置文件。"
            return
        }
        qrImage = image
    }

    func export(_ client: Client, native: Bool = false) {
        guard let content = run(native ? "conf" : "profile", peer: client.id) else { return }
        guard content.hasPrefix(native || client.kind == .ios ? "[Interface]" : "# Harbor") else { message = content; return }
        let url = cache.appendingPathComponent(native ? client.basename + ".conf" : client.filename)
        do {
            try FileManager.default.createDirectory(at: cache, withIntermediateDirectories: true)
            try Data(content.utf8).write(to: url, options: [.atomic, .completeFileProtection])
            share = ShareFile(url: url)
        } catch { message = "无法保存配置，请检查可用空间。" }
    }
}
#endif
