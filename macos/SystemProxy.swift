import Foundation
import Security
import SystemConfiguration

// Only touch the primary service, and never take over an active proxy.
// Save the six fields we own before committing. A crash can then be recovered
// on the next launch without replacing changes made by another app.
final class SystemProxy {
    typealias Settings = [String: Any]
    static let key = "ownedSystemProxy"
    private var auth: AuthorizationRef?
    private var defaults: UserDefaults { .standard }
    var enabled: Bool { defaults.dictionary(forKey: Self.key) != nil }
    deinit { if let auth { AuthorizationFree(auth, []) } }

    struct Failure: LocalizedError {
        let errorDescription: String?
        init(_ message: String) { errorDescription = message }
    }

    static func values(_ port: Int) -> Settings {
        ["HTTPEnable": 1, "HTTPProxy": "127.0.0.1", "HTTPPort": port,
         "HTTPSEnable": 1, "HTTPSProxy": "127.0.0.1", "HTTPSPort": port]
    }

    static func busy(_ settings: Settings) -> Bool {
        ["HTTPEnable","HTTPSEnable","SOCKSEnable","ProxyAutoConfigEnable","ProxyAutoDiscoveryEnable"]
            .contains { (settings[$0] as? NSNumber)?.boolValue == true }
    }

    static func restored(_ current: Settings, original: Settings, port: Int) -> Settings {
        var revised = current
        for scheme in ["HTTP", "HTTPS"] {
            guard current[scheme + "Proxy"] as? String == "127.0.0.1",
                  current[scheme + "Port"] as? Int == port else { continue }
            for suffix in ["Enable", "Proxy", "Port"] {
                let field = scheme + suffix
                revised[field] = original[field]
            }
        }
        return revised
    }

    func change(enable: Bool, port: Int) throws {
        guard enabled != enable else { return }
        let previous = defaults.dictionary(forKey: Self.key)
        let global = SCDynamicStoreCopyValue(nil, "State:/Network/Global/IPv4" as CFString) as? Settings
        guard let serviceID = (enable ? global?["PrimaryService"] : previous?["service"]) as? String else {
            throw Failure("找不到当前网络服务，请检查 Wi-Fi 或以太网连接。")
        }
        if enable, let active = SCDynamicStoreCopyProxies(nil) as? Settings, Self.busy(active) {
            throw Failure("已有系统代理在运行，请先在原应用中关闭代理。")
        }
        if auth == nil { _ = AuthorizationCreate(nil, nil, [], &auth) }
        guard let auth, let prefs = SCPreferencesCreateWithAuthorization(nil, "Harbor" as CFString, nil, auth),
              SCPreferencesLock(prefs, false) else {
            throw Failure("无法修改网络设置，请允许系统授权后重试。")
        }
        defer { SCPreferencesUnlock(prefs) }
        guard let service = SCNetworkServiceCopy(prefs, serviceID as CFString),
              let proto = SCNetworkServiceCopyProtocol(service, kSCNetworkProtocolTypeProxies),
              SCNetworkProtocolGetEnabled(proto) else { throw Failure("此网络服务不支持设置系统代理。") }
        let current = SCNetworkProtocolGetConfiguration(proto) as? Settings ?? [:]
        var revised = current
        if enable {
            guard !Self.busy(current) else { throw Failure("当前网络已配置其他代理，请先关闭。") }
            let changes = Self.values(port)
            let saved = current.filter { changes[$0.key] != nil }
            defaults.set(["service": serviceID, "port": port, "original": saved] as Settings, forKey: Self.key)
            defaults.synchronize()
            revised.merge(changes) { _, new in new }
        } else if let original = previous?["original"] as? Settings, let oldPort = previous?["port"] as? Int {
            revised = Self.restored(current, original: original, port: oldPort)
        } else { throw Failure("缺少代理备份，请检查系统网络设置。") }
        if !NSDictionary(dictionary: current).isEqual(to: revised) {
            guard SCNetworkProtocolSetConfiguration(proto, revised as CFDictionary), SCPreferencesCommitChanges(prefs) else {
                if enable { defaults.removeObject(forKey: Self.key) }
                throw Failure("系统未允许保存代理设置。")
            }
        }
        guard SCPreferencesApplyChanges(prefs) else {
            throw Failure("网络设置未生效，请在 Harbor 中关闭系统代理后重试。")
        }
        if !enable { defaults.removeObject(forKey: Self.key) }
    }
}
