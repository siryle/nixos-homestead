import SwiftUI
import WidgetKit
import ActivityKit
import UserNotifications
import CryptoKit

@MainActor
final class MobileDelegate: NSObject, UIApplicationDelegate {
    static var current: MobileDelegate?
    weak var app: AppState?
    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
        let hex = token.map { String(format: "%02x", $0) }.joined()
        guard let app, app.isAuthenticated, app.activeProfile.id == UserDefaults.standard.string(forKey: "push.profile") else { return }
        Task {
            do {
                try await app.api.push(hex, enabled: true)
                KeychainStore.set(hex, account: "push.token")
                app.showToast("已绑定 NAS 通知")
            } catch { app.showToast(error.localizedDescription, isError: true) }
        }
    }
    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        app?.showToast(error.localizedDescription, isError: true)
    }
}

@MainActor
final class Discovery: NSObject, ObservableObject, @preconcurrency NetServiceBrowserDelegate, @preconcurrency NetServiceDelegate {
    private let browser = NetServiceBrowser()
    private var pending: [NetService] = []
    @Published var urls: [String] = []
    func scan() {
        browser.stop()
        urls = []; pending = []
        browser.delegate = self
        browser.searchForServices(ofType: "_http._tcp.", inDomain: "local.")
    }
    func stop() { browser.stop(); pending.forEach { $0.stop() }; pending = [] }
    func netServiceBrowser(_ browser: NetServiceBrowser, didFind service: NetService, moreComing: Bool) {
        guard service.name.hasSuffix(" HarborDesk") else { return }
        pending.append(service)
        service.delegate = self
        service.resolve(withTimeout: 5)
    }
    func netServiceDidResolveAddress(_ sender: NetService) {
        guard let raw = sender.hostName, sender.port > 0 else { return }
        let host = raw.trimmingCharacters(in: CharacterSet(charactersIn: "."))
        guard host.hasSuffix(".local"), host.range(of: #"^[A-Za-z0-9.-]+$"#, options: .regularExpression) != nil else { return }
        let url = "http://\(host):\(sender.port)"
        if !urls.contains(url) { urls.append(url) }
    }
}

@MainActor
final class UploadLive {
    private var activity: Activity<UploadAttributes>?
    private var last = -1
    init(count: Int) {
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        activity = try? Activity.request(attributes: UploadAttributes(count: count),
            content: ActivityContent(state: .init(percent: 0), staleDate: Date().addingTimeInterval(600)), pushType: nil)
    }
    func progress(_ value: Double) {
        let n = min(100, Int(value * 100))
        guard n > last, let activity else { return }
        last = n
        nonisolated(unsafe) let act = activity
        Task { await act.update(ActivityContent(state: .init(percent: n), staleDate: Date().addingTimeInterval(600))) }
    }
    func finish() {
        guard let activity else { return }
        nonisolated(unsafe) let act = activity
        Task { await act.end(nil, dismissalPolicy: .immediate) }
    }
}

@MainActor
enum MobileTools {
    static func widget(_ text: String) {
        UserDefaults(suiteName: SharedNAS.group)?.set(text, forKey: "summary")
        WidgetCenter.shared.reloadTimelines(ofKind: "NASStatus")
    }
    static func inbox() -> [URL] {
        guard let root = SharedNAS.inbox else { return [] }
        let fm = FileManager.default
        return ((try? fm.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)) ?? []).flatMap { dir -> [URL] in
            guard UUID(uuidString: dir.lastPathComponent) != nil else { return [] }
            return (try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil, options: [.skipsHiddenFiles])) ?? []
        }
    }
    struct Pin: Codable, Identifiable {
        let id: UUID
        let mount: String
        let path: String
        let name: String
        var modified: String?
        var size: Int64
        var url: URL {
            URL.documentsDirectory.appendingPathComponent("离线收藏").appendingPathComponent(id.uuidString).appendingPathComponent(name)
        }
    }
    static func pinKey(_ profile: ServerProfile) -> String { "hd.offline." + profile.id }
    static func pins(_ profile: ServerProfile) -> [Pin] {
        (try? JSONDecoder().decode([Pin].self, from: UserDefaults.standard.data(forKey: pinKey(profile)) ?? Data())) ?? []
    }
    static func remove(_ pin: Pin, profile: ServerProfile) throws {
        if FileManager.default.fileExists(atPath: pin.url.path) { try FileManager.default.removeItem(at: pin.url) }
        UserDefaults.standard.set(try JSONEncoder().encode(pins(profile).filter { $0.id != pin.id }), forKey: pinKey(profile))
    }
    static func keep(_ item: FileItem, mount: String, app: AppState) async throws {
        let profile = app.activeProfile
        let api = app.api
        guard !item.isDir, !item.name.contains("/"), !["", ".", ".."].contains(item.name) else { throw URLError(.badURL) }
        let prior = pins(profile).first { $0.mount == mount && $0.path == item.relPath }
        let pin = Pin(id: prior?.id ?? UUID(), mount: mount, path: item.relPath, name: item.name, modified: item.modTime, size: item.size)
        let fm = FileManager.default
        if prior != nil, fm.fileExists(atPath: pin.url.path) {
            let attributes = try fm.attributesOfItem(atPath: pin.url.path)
            guard attributes[.type] as? FileAttributeType == .typeRegular,
                  let saved = UserDefaults.standard.object(forKey: pin.id.uuidString) as? Date,
                  (attributes[.modificationDate] as? Date) == saved else { throw CocoaError(.fileWriteFileExists) }
            if prior?.modified == item.modTime, prior?.size == item.size { return }
        }
        let src = try await api.downloadFileForPreview(mountId: mount, relPath: item.relPath, fileName: item.name, sizeHint: item.size, download: true)
        guard app.api === api, !Task.isCancelled else { return }
        let dir = pin.url.deletingLastPathComponent()
        try fm.createDirectory(at: dir, withIntermediateDirectories: true)
        let tmp = dir.appendingPathComponent(UUID().uuidString)
        try fm.copyItem(at: src, to: tmp)
        defer { try? fm.removeItem(at: tmp) }
        try fm.setAttributes([.protectionKey: FileProtectionType.complete], ofItemAtPath: tmp.path)
        if fm.fileExists(atPath: pin.url.path) {
            let attributes = try fm.attributesOfItem(atPath: pin.url.path)
            guard let saved = UserDefaults.standard.object(forKey: pin.id.uuidString) as? Date, (attributes[.modificationDate] as? Date) == saved else { throw CocoaError(.fileWriteFileExists) }
            _ = try fm.replaceItemAt(pin.url, withItemAt: tmp)
        } else { try fm.moveItem(at: tmp, to: pin.url) }
        let attrs = try fm.attributesOfItem(atPath: pin.url.path)
        UserDefaults.standard.set(attrs[.modificationDate], forKey: pin.id.uuidString)
        UserDefaults.standard.set(try JSONEncoder().encode(pins(profile).filter { $0.id != pin.id } + [pin]), forKey: pinKey(profile))
    }
    static func sync(_ app: AppState) async {
        let api = app.api
        for pin in pins(app.activeProfile) {
            guard !Task.isCancelled, app.api === api else { return }
            let dir = pin.path.split(separator: "/").dropLast().joined(separator: "/")
            if let list = try? await api.fetchFiles(mountId: pin.mount, path: dir), let item = list.items.first(where: { $0.relPath == pin.path }), app.api === api {
                do { try await keep(item, mount: pin.mount, app: app) }
                catch { app.showToast("离线副本未更新，请检查本地修改或存储空间", isError: true) }
            }
        }
    }
}
