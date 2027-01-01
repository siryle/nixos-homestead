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
    case usbCopy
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
    var pendingFileNavigation: PendingFileNavigation?
    var selectedMountId: String?

    // Preferences
    var appearance: AppAppearance {
        didSet { UserDefaults.standard.set(appearance.rawValue, forKey: "harbordesk.ios.appearance") }
    }
    var biometricEnabled: Bool {
        didSet {
            UserDefaults.standard.set(biometricEnabled, forKey: "harbordesk.ios.biometric")
            if !biometricEnabled {
                for p in profiles {
                    KeychainStore.delete(account: KeychainStore.passwordKey(for: p.id))
                }
            }
        }
    }

    // Live NAS Snapshot
    var status: SystemStatus?
    var hardware: HardwareInfo?
    var infra: InfraStatus?
    var systemOverview: HostSystemOverview?
    var mounts: [MountItem] = []
    var dockerState: DockerStateResponse?
    var tasks: [WorkspaceTask] = []
    var isReachable: Bool = true
    var lastRefreshError: String?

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

    func deleteProfile(_ profile: ServerProfile) {
        KeychainStore.delete(account: KeychainStore.passwordKey(for: profile.id))
        KeychainStore.delete(account: KeychainStore.sessionCookieKey(for: profile.id))
        profiles.removeAll { $0.id == profile.id }
        if profiles.isEmpty {
            profiles = [.defaultProfile]
        }
        ServerProfileStore.saveProfiles(profiles)
        if activeProfile.id == profile.id {
            selectProfile(profiles[0])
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
            // Only an explicitly paired profile may be used, with its own cookie and isolated session.
            if let failure = error as? URLError, [.timedOut, .cannotConnectToHost, .cannotFindHost, .notConnectedToInternet, .networkConnectionLost].contains(failure.code),
               let id = UserDefaults.standard.string(forKey: "fallback." + activeProfile.id),
               let profile = profiles.first(where: { $0.id == id && $0.id != activeProfile.id }),
               let url = profile.normalizedURL, let token = KeychainStore.get(account: KeychainStore.sessionCookieKey(for: profile.id)) {
                let candidate = HarborDeskAPI(baseURL: url)
                candidate.restoreSessionCookie(token)
                if let user = try? await candidate.fetchAuthMe(), user.username == profile.username {
                    api.invalidateSessions()
                    api = candidate
                    activeProfile = profile
                    currentUser = user
                    await refreshDashboard()
                    startTaskStream()
                    return
                }
                candidate.invalidateSessions()
            }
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
            if rememberPassword && biometricEnabled && !password.isEmpty {
                KeychainStore.setPassword(password, for: updatedProfile.id)
            } else {
                KeychainStore.delete(account: KeychainStore.passwordKey(for: updatedProfile.id))
            }

            currentUser = user
            isReachable = true
            lastRefreshError = nil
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
        HarborDeskAPI.clearUploadResumeKeys()
        ThumbnailCache.shared.clear()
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
        pendingSystemDestination = nil
        pendingFileNavigation = nil
        status = nil
        isDemo = false
        selectedMountId = nil
        isReachable = true
        lastRefreshError = nil
        MobileTools.widget("已退出登录")
        if UserDefaults.standard.string(forKey: "push.profile") == activeProfile.id, let token = KeychainStore.get(account: "push.token") {
            try? await previous.push(token, enabled: false)
            KeychainStore.delete(account: "push.token")
            UserDefaults.standard.removeObject(forKey: "push.profile")
        }
        try? await previous.logout()
        previous.clearCookies()
        previous.invalidateSessions()
    }

    func refreshDockerFresh() async {
        guard isAuthenticated, isAdmin else { return }
        let api = self.api
        do {
            let fresh = try await api.fetchDockerState(fresh: true)
            guard self.api === api, isAuthenticated else { return }
            dockerState = fresh
            isReachable = true
            lastRefreshError = nil
        } catch HarborDeskAPIError.unauthorized {
            guard self.api === api, isAuthenticated else { return }
            await signOut()
            showToast("登录状态已过期，请重新登录", isError: true)
        } catch {
            // Keep existing state; manual pull-to-refresh surfaces errors.
        }
    }

    func refreshDashboard() async {
        guard isAuthenticated else { return }

        let api = self.api
        let statusResult: Result<SystemStatus, Error>
        do {
            statusResult = .success(try await api.fetchStatus())
        } catch {
            statusResult = .failure(error)
        }

        if case .failure(let err) = statusResult {
            guard self.api === api, isAuthenticated else { return }
            if case HarborDeskAPIError.unauthorized = err {
                await signOut()
                showToast("登录状态已过期，请重新登录", isError: true)
                return
            }
            isReachable = false
            MobileTools.widget("上次连接失败")
            lastRefreshError = err.localizedDescription
            return
        }

        async let mountsTask: Result<[MountItem], Error> = {
            do { return .success(try await api.fetchMounts()) } catch { return .failure(error) }
        }()
        async let hwTask = isAdmin ? (try? api.fetchHardware()) : nil
        async let infraTask = isAdmin ? (try? api.fetchInfraStatus()) : nil
        async let dockerTask = isAdmin ? (try? api.fetchDockerState()) : nil
        async let sysTask = isAdmin ? (try? api.fetchSystemOverview()) : nil
        async let tasksList = isDemo ? nil : (try? api.fetchTasks())

        let (msRes, hw, inf, dk, sys, ts) = await (mountsTask, hwTask, infraTask, dockerTask, sysTask, tasksList)
        guard self.api === api, isAuthenticated else { return }
        if case .failure(let err) = msRes, case HarborDeskAPIError.unauthorized = err {
            await signOut()
            showToast("登录状态已过期，请重新登录", isError: true)
            return
        }

        isReachable = true
        lastRefreshError = nil
        if case .success(let st) = statusResult { status = st }
        if case .success(let ms) = msRes {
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
        MobileTools.widget("在线 · \(activeTasks.count) 项任务\n\(Date().formatted(date: .omitted, time: .shortened)) 更新")
    }

    func navigateToSystem(_ dest: SystemDestination) {
        pendingSystemDestination = dest
        selectedTab = .system
    }

    func navigateToFile(_ file: FileItem) {
        let mid = file.mountId ?? selectedMountId ?? mounts.first?.id ?? ""
        guard !mid.isEmpty else {
            selectedTab = .files
            return
        }
        let folder: String
        if file.isDir {
            folder = file.relPath
        } else {
            let ns = file.relPath as NSString
            let parent = ns.deletingLastPathComponent
            folder = (parent == "." || parent == "/") ? "" : parent
        }
        selectedMountId = mid
        pendingFileNavigation = PendingFileNavigation(
            mountId: mid,
            folder: folder,
            highlightRelPath: file.isDir ? nil : file.relPath
        )
        selectedTab = .files
    }

    func startTaskStream() {
        sseTask?.cancel()
        guard !isDemo, isAuthenticated else { return }
        sseTask = Task { [weak self] in
            var activeDockerTaskIds = Set<String>()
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
                    let nextDockerActive = Set(
                        incoming.filter { $0.isActive && $0.source == "containers" }.map(\.id)
                    )
                    let finishedDocker = activeDockerTaskIds.subtracting(nextDockerActive)
                    activeDockerTaskIds = nextDockerActive
                    if !finishedDocker.isEmpty && self.isAdmin {
                        Task { [weak self] in
                            await self?.refreshDockerFresh()
                        }
                    }
                }
                if Task.isCancelled || !self.isAuthenticated { break }
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }
}
