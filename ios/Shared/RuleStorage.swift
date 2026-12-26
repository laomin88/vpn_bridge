import Foundation

enum RuleStorage {
    static let marker = "@harbor-current-v1"
    static let issue: String = {
        let files = FileManager.default
        #if os(iOS) && !targetEnvironment(simulator)
        guard let group = Bundle.main.object(forInfoDictionaryKey: "HarborRulesGroup") as? String,
              let root = files.containerURL(forSecurityApplicationGroupIdentifier: group)
        else { return "无法访问规则目录，请检查 Harbor 与 VPN 扩展的 App Groups 签名。" }
        #else
        let root = files.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent(Bundle.main.bundleIdentifier ?? "app.harbor.mac")
        #endif
        var folder = root.appendingPathComponent("Rules", isDirectory: true)
        let legacy = UserDefaults.standard.string(forKey: "proxyRuleText") ?? ""
        let error = core("rulesOpen", folder.path, legacy)
        if error.isEmpty {
            var values = URLResourceValues()
            values.isExcludedFromBackup = true
            try? folder.setResourceValues(values)
            UserDefaults.standard.removeObject(forKey: "proxyRuleText")
        }
        return error
    }()
}
