import Foundation
import Observation
import SwiftUI

enum MainTab: String, Hashable, CaseIterable {
    case home
    case files
    case docker
    case monitor
    case system

    var title: String {
        switch self {
        case .home: return "首页"
        case .files: return "文件"
        case .docker: return "容器"
        case .monitor: return "监控"
        case .system: return "我的"
        }
    }

    var icon: String {
        switch self {
        case .home: return "house.fill"
        case .files: return "folder.fill"
        case .docker: return "shippingbox.fill"
        case .monitor: return "waveform.path.ecg"
        case .system: return "person.crop.circle.fill"
        }
    }
}

enum SystemDestination: Hashable {
    case disks
    case backup
    case ups
    case network
    case smb
    case updates
    case logs
}

@MainActor
@Observable
final class AppState {
    // Connection & Auth
    var profiles: [ServerProfile]
    var activeProfile: ServerProfile
    var currentUser: AuthUser?
    var isBootstrapping: Bool = true
    var isDemo: Bool = false

    // Navigation (Pure iPhone 5-tab architecture — NO desktop mode)
    var selectedTab: MainTab = .home
    var pendingSystemDestination: SystemDestination?
    var selectedMountId: String?

    // Preferences
    var appearance: AppAppearance {
        didSet { UserDefaults.standard.set(appearance.rawValue, forKey: "harbordesk.ios.appearance") }
    }
    var biometricEnabled: Bool {
        didSet { UserDefaults.standard.set(biometricEnabled, forKey: "harbordesk.ios.biometric") }
    }

    // Live NAS Snapshot
    var status: SystemStatus?
    var hardware: HardwareInfo?
    var infra: InfraStatus?
    var systemOverview: HostSystemOverview?
    var mounts: [MountItem] = []
    var dockerState: DockerStateResponse?
    var tasks: [WorkspaceTask] = []
    var isRefreshing: Bool = false

    // Global Toast
    var toastMessage: String?
    var toastIsError: Bool = false

    private(set) var api: HarborDeskAPI
    private var sseTask: Task<Void, Never>?
    private var toastClearTask: Task<Void, Never>?

    init() {
        let savedProfiles = ServerProfileStore.loadProfiles()
        let savedActiveId = ServerProfileStore.loadActiveId()
        let initial = savedProfiles.first(where: { $0.id == savedActiveId }) ?? savedProfiles[0]
        self.profiles = savedProfiles
        self.activeProfile = initial

        let savedApp = UserDefaults.standard.string(forKey: "harbordesk.ios.appearance")
            .flatMap(AppAppearance.init(rawValue:)) ?? .system
        self.appearance = savedApp
        self.biometricEnabled = UserDefaults.standard.bool(forKey: "harbordesk.ios.biometric")

        let url = initial.normalizedURL ?? URL(string: "http://10.10.10.10")!
        self.api = HarborDeskAPI(baseURL: url)
        if let savedCookie = KeychainStore.get(account: KeychainStore.sessionCookieKey(for: initial.id)) {
            self.api.restoreSessionCookie(savedCookie)
        }
    }

    var isAuthenticated: Bool { currentUser != nil }
    var isAdmin: Bool { isDemo || (currentUser?.isAdmin ?? false) }
    var activeTasks: [WorkspaceTask] { tasks.filter(\.isActive) }

    var storagePools: [MountItem] {
        var seen = Set<String>()
        var result: [MountItem] = []
        for m in mounts {
            guard let disk = m.disk, (disk.total ?? 0) > 0 else { continue }
            let key = disk.id ?? "mount:\(m.id)"
            if seen.insert(key).inserted {
                result.append(m)
            }
        }
        return result
    }

    func showToast(_ message: String, isError: Bool = false) {
        toastClearTask?.cancel()
        toastMessage = message
        toastIsError = isError
        toastClearTask = Task {
            try? await Task.sleep(for: .seconds(3.2))
            if !Task.isCancelled {
                toastMessage = nil
            }
        }
    }

    func selectProfile(_ profile: ServerProfile) {
        activeProfile = profile
        ServerProfileStore.saveActiveId(profile.id)
        if let url = profile.normalizedURL {
            let old = api
            old.clearCookies()
            old.invalidateSessions()
            api = HarborDeskAPI(baseURL: url)
            if let cookie = KeychainStore.get(account: KeychainStore.sessionCookieKey(for: profile.id)) {
                api.restoreSessionCookie(cookie)
            }
        }
    }

    func upsertProfile(_ profile: ServerProfile, preserveActiveSession: Bool = false) {
        if let idx = profiles.firstIndex(where: { $0.id == profile.id }) {
            profiles[idx] = profile
        } else {
            profiles.append(profile)
        }
        ServerProfileStore.saveProfiles(profiles)
        if preserveActiveSession {
            activeProfile = profile
            ServerProfileStore.saveActiveId(profile.id)
        } else {
            selectProfile(profile)
        }
    }

    func bootstrapSession() async {
        isBootstrapping = true
        defer { isBootstrapping = false }
        guard activeProfile.normalizedURL != nil else { return }

        do {
            let st = try await api.fetchStatus()
            status = st
            isDemo = st.demo == true
            if isDemo {
                currentUser = AuthUser(id: 0, username: "admin", role: "admin")
                await refreshDashboard()
                return
            }
            let user = try await api.fetchAuthMe()
            currentUser = user
            await refreshDashboard()
            startTaskStream()
        } catch {
            // Stay on LoginView quietly so user can sign in or adjust server URL
            currentUser = nil
        }
    }

    func signIn(
        serverURL: String,
        username: String,
        password: String,
        totpCode: String? = nil,
        rememberPassword: Bool = true
    ) async throws {
        guard let url = HDFormat.normalizeServerURL(serverURL) else {
            throw HarborDeskAPIError.invalidURL
        }
        let nextAPI = HarborDeskAPI(baseURL: url)
        do {
            var st = try await nextAPI.fetchStatus()
            let demoMode = st.demo == true

            let user: AuthUser
            var issuedToken: String?
            if demoMode {
                user = AuthUser(id: 0, username: username.isEmpty ? "admin" : username, role: "admin")
            } else {
                let loginRes = try await nextAPI.login(username: username, password: password, totpCode: totpCode)
                user = loginRes.user
                issuedToken = loginRes.token ?? nextAPI.currentSessionCookieValue()
                if let authedStatus = try? await nextAPI.fetchStatus() {
                    st = authedStatus
                }
            }

            let oldAPI = self.api
            oldAPI.clearCookies()
            oldAPI.invalidateSessions()
            self.api = nextAPI
            self.status = st
            self.isDemo = demoMode

            let key = ServerProfile.identity(url, user.username)
            let profileID = profiles.first(where: { $0.identity == key })?.id ?? UUID().uuidString
            let updatedProfile = ServerProfile(
                id: profileID,
                name: st.hostname?.isEmpty == false ? st.hostname! : (url.host ?? "NAS"),
                baseURL: url.absoluteString,
                username: user.username
            )
            if let token = issuedToken, !token.isEmpty {
                nextAPI.restoreSessionCookie(token)
                KeychainStore.set(token, account: KeychainStore.sessionCookieKey(for: updatedProfile.id))
            }
            upsertProfile(updatedProfile, preserveActiveSession: true)
            if rememberPassword && !password.isEmpty {
                KeychainStore.set(password, account: KeychainStore.passwordKey(for: updatedProfile.id))
            } else if !rememberPassword {
                KeychainStore.delete(account: KeychainStore.passwordKey(for: updatedProfile.id))
            }

            currentUser = user
            await refreshDashboard()
            if !isDemo {
                startTaskStream()
            }
        } catch {
            nextAPI.invalidateSessions()
            throw error
        }
    }

    func signOut() async {
        sseTask?.cancel()
        sseTask = nil
        let previous = api
        api = HarborDeskAPI(baseURL: previous.baseURL)
        HarborDeskAPI.clearPreviewCache()
        URLCache.shared.removeAllCachedResponses()
        KeychainStore.delete(account: KeychainStore.sessionCookieKey(for: activeProfile.id))
        currentUser = nil
        dockerState = nil
        mounts = []
        hardware = nil
        infra = nil
        systemOverview = nil
        tasks = []
        selectedTab = .home
        status = nil
        isDemo = false
        selectedMountId = nil
        try? await previous.logout()
        previous.clearCookies()
        previous.invalidateSessions()
    }

    func refreshDashboard() async {
        guard isAuthenticated else { return }
        isRefreshing = true
        defer { isRefreshing = false }

        let api = self.api
        async let stTask = try? api.fetchStatus()
        async let mountsTask = try? api.fetchMounts()
        async let hwTask = isAdmin ? (try? api.fetchHardware()) : nil
        async let infraTask = isAdmin ? (try? api.fetchInfraStatus()) : nil
        async let dockerTask = isAdmin ? (try? api.fetchDockerState()) : nil
        async let sysTask = isAdmin ? (try? api.fetchSystemOverview()) : nil
        async let tasksList = isDemo ? nil : (try? api.fetchTasks())

        let (st, ms, hw, inf, dk, sys, ts) = await (stTask, mountsTask, hwTask, infraTask, dockerTask, sysTask, tasksList)
        guard self.api === api, isAuthenticated else { return }
        if let st { status = st }
        if let ms {
            mounts = ms
            if selectedMountId == nil || !ms.contains(where: { $0.id == selectedMountId }) {
                selectedMountId = ms.first?.id
            }
        }
        if let hw { hardware = hw }
        if let inf { infra = inf }
        if let dk { dockerState = dk }
        if let sys { systemOverview = sys }
        if let ts { tasks = ts }
    }

    func navigateToSystem(_ dest: SystemDestination) {
        pendingSystemDestination = dest
        selectedTab = .system
    }

    func startTaskStream() {
        sseTask?.cancel()
        guard !isDemo, isAuthenticated else { return }
        sseTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, self.isAuthenticated else { break }
                for await incoming in self.api.streamTasks(onUnauthorized: { [weak self] in
                    await MainActor.run {
                        guard let self, self.isAuthenticated else { return }
                        Task {
                            await self.signOut()
                            self.showToast("登录状态已过期，请重新登录", isError: true)
                        }
                    }
                }) {
                    if Task.isCancelled { break }
                    self.tasks = incoming
                }
                if Task.isCancelled || !self.isAuthenticated { break }
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }
}
