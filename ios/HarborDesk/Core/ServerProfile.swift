import Foundation

struct ServerProfile: Codable, Identifiable, Equatable, Hashable {
    var id: String
    var name: String
    var baseURL: String
    var username: String

    static let defaultProfile = ServerProfile(
        id: "default-homeserver",
        name: "homeserver",
        baseURL: "http://10.10.10.10",
        username: "admin"
    )

    var normalizedURL: URL? {
        HDFormat.normalizeServerURL(baseURL)
    }

    static func identity(_ url: URL, _ user: String) -> String {
        let scheme = url.scheme?.lowercased() ?? ""
        let port = url.port ?? (scheme == "https" ? 443 : 80)
        return "\(scheme)://[\(url.host?.lowercased() ?? "")]:\(port)/\(user.trimmingCharacters(in: .whitespacesAndNewlines))"
    }

    var identity: String? { normalizedURL.map { Self.identity($0, username) } }

    var displayHost: String {
        guard let url = normalizedURL, let host = url.host else { return baseURL }
        if let port = url.port {
            return "\(host):\(port)"
        }
        return host
    }
}

enum ServerProfileStore {
    private static let profilesKey = "harbordesk.ios.serverProfiles.v1"
    private static let activeIdKey = "harbordesk.ios.activeServerId.v1"

    static func loadProfiles() -> [ServerProfile] {
        guard let data = UserDefaults.standard.data(forKey: profilesKey),
              let decoded = try? JSONDecoder().decode([ServerProfile].self, from: data),
              !decoded.isEmpty else {
            return [.defaultProfile]
        }
        return decoded
    }

    static func saveProfiles(_ profiles: [ServerProfile]) {
        guard let data = try? JSONEncoder().encode(profiles) else { return }
        UserDefaults.standard.set(data, forKey: profilesKey)
    }

    static func loadActiveId() -> String? {
        UserDefaults.standard.string(forKey: activeIdKey)
    }

    static func saveActiveId(_ id: String?) {
        UserDefaults.standard.set(id, forKey: activeIdKey)
    }
}
