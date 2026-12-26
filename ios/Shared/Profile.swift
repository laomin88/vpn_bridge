import Foundation
import Security

func core(_ op: String, _ address: String = "", _ secret: String = "",
          _ port: Int = 0, _ peer: Int = 0) -> String {
    let result = HarborCall(op, address, secret, Int32(port), Int32(peer))!
    defer { free(result) }
    return String(cString: result)
}

struct Profile: Decodable {
    let endpoint: String
    let address: String
    let dns: String
    let mtu: Int

    static func inspect(_ text: String) -> Profile? {
        guard text.utf8.count <= 4096, !text.utf8.contains(0) else { return nil }
        return try? JSONDecoder().decode(Self.self, from: Data(core("inspect", "", text).utf8))
    }

    // The extension shares only this client item. Server credentials stay
    // in the main app's default access group.
    private static var query: [String: Any] {
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: "app.harbor.client",
            kSecAttrAccount as String: "wireguard"
        ]
        #if !targetEnvironment(simulator)
        q[kSecAttrAccessGroup as String] = Bundle.main.object(forInfoDictionaryKey: "HarborGroup") as? String
        #endif
        return q
    }

    static func load() -> String? {
        var q = query
        q[kSecReturnData as String] = true
        var item: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &item) == errSecSuccess,
              let bytes = item as? Data else { return nil }
        return String(data: bytes, encoding: .utf8)
    }

    static func store(_ text: String?) -> Bool {
        guard let text else {
            let result = SecItemDelete(query as CFDictionary)
            return result == errSecSuccess || result == errSecItemNotFound
        }
        guard inspect(text) != nil else { return false }
        let fields: [String: Any] = [
            kSecValueData as String: Data(text.utf8),
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        ]
        let status = SecItemUpdate(query as CFDictionary, fields as CFDictionary)
        if status != errSecItemNotFound { return status == errSecSuccess }
        return SecItemAdd(query.merging(fields) { _, b in b } as CFDictionary, nil) == errSecSuccess
    }
}
