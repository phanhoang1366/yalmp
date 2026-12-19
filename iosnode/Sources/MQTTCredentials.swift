import Foundation
import Security

struct MQTTCredentials: Codable {
    var username = ""
    var password = ""

    private static let key: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: Bundle.main.bundleIdentifier ?? "org.slopewatch.iosnode",
        kSecAttrAccount as String: "mqtt"
    ]

    static func load() -> MQTTCredentials {
        var query = key
        query[kSecReturnData as String] = true
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data,
              let credentials = try? JSONDecoder().decode(Self.self, from: data) else { return Self() }
        return credentials
    }

    func save() -> Bool {
        if username.isEmpty, password.isEmpty {
            let result = SecItemDelete(Self.key as CFDictionary)
            return result == errSecSuccess || result == errSecItemNotFound
        }
        guard let data = try? JSONEncoder().encode(self) else { return false }
        let changes: [String: Any] = [kSecValueData as String: data]
        let status = SecItemUpdate(Self.key as CFDictionary, changes as CFDictionary)
        if status == errSecSuccess { return true }
        guard status == errSecItemNotFound else { return false }
        var item = Self.key
        item[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        item[kSecValueData as String] = data
        return SecItemAdd(item as CFDictionary, nil) == errSecSuccess
    }
}
