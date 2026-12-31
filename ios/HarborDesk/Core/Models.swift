import Foundation

// MARK: - Auth & System Status

struct AuthUser: Codable, Equatable {
    let id: Int
    let username: String
    let role: String

    var isAdmin: Bool { role == "admin" }
}

struct AuthMeWrapper: Codable {
    let user: AuthUser?
    let id: Int?
    let username: String?
    let role: String?

    var resolvedUser: AuthUser? {
        if let user { return user }
        if let id, let username, let role {
            return AuthUser(id: id, username: username, role: role)
        }
        return nil
    }
}

struct AuthLoginResponse: Codable {
    let user: AuthUser
    let token: String?
}

struct SystemStatus: Codable {
    let app: String?
    let version: String?
    let mode: String?
    let demo: Bool?
    let hostname: String?
    let os: String?
    let arch: String?
    let goVersion: String?
    let dataDir: String?
    let stacksDir: String?
    let ffmpeg: Bool?
    let time: String?
}

struct FanInfo: Codable, Identifiable {
    var id: String { label }
    let label: String
    let rpm: Int
}

struct HardwareDiskInfo: Codable, Identifiable {
    var id: String { device }
    let device: String
    let model: String?
    let kind: String?
    let sizeBytes: Int64?
    let tempC: Double?
}

struct HardwareInfo: Codable {
    let cpuCores: Int?
    let cpuThreads: Int?
    let cpuModel: String?
    let cpuTempC: Double?
    let fans: [FanInfo]?
    let disks: [HardwareDiskInfo]?
    let demo: Bool?
}

// MARK: - Storage Mounts & Files

struct MountDiskUsage: Codable, Equatable {
    let id: String?
    let total: Int64?
    let used: Int64?
    let free: Int64?

    var usedRatio: Double {
        guard let total, total > 0, let used else { return 0 }
        return min(1, max(0, Double(used) / Double(total)))
    }
}

struct MountItem: Codable, Identifiable, Equatable {
    let id: String
    let name: String
    let kind: String
    let path: String?
    let access: String?
    let slug: String?
    let online: Bool?
    let disk: MountDiskUsage?

    var isWritable: Bool { access == "rw" && kind != "115" }

    var kindLabel: String {
        switch kind {
        case "115": return "115网盘"
        case "smb": return "SMB"
        default: return "本地盘"
        }
    }

    enum CodingKeys: String, CodingKey {
        case id, name, kind, path, access, slug, online, disk
    }

    init(
        id: String,
        name: String,
        kind: String,
        path: String? = nil,
        access: String? = "rw",
        slug: String? = nil,
        online: Bool? = true,
        disk: MountDiskUsage? = nil
    ) {
        self.id = id
        self.name = name
        self.kind = kind
        self.path = path
        self.access = access
        self.slug = slug
        self.online = online
        self.disk = disk
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if let intId = try? c.decode(Int.self, forKey: .id) {
            id = String(intId)
        } else {
            id = (try? c.decode(String.self, forKey: .id)) ?? UUID().uuidString
        }
        name = (try? c.decode(String.self, forKey: .name)) ?? "存储卷"
        kind = (try? c.decode(String.self, forKey: .kind)) ?? "local"
        path = try? c.decode(String.self, forKey: .path)
        access = try? c.decode(String.self, forKey: .access)
        slug = try? c.decode(String.self, forKey: .slug)
        online = try? c.decode(Bool.self, forKey: .online)
        disk = try? c.decode(MountDiskUsage.self, forKey: .disk)
    }
}

struct MountsResponse: Codable {
    let mounts: [MountItem]?
}

struct FileItem: Codable, Identifiable, Hashable {
    var id: String { "\(mountId ?? "")::\(relPath)" }
    let mountId: String?
    let name: String
    let relPath: String
    let isDir: Bool
    let size: Int64
    let modTime: String?
    let perm: String?
    let starred: Bool
    let hasThumb: Bool
    let kind: String?

    enum CodingKeys: String, CodingKey {
        case mountId, name, relPath, isDir, size, modTime, perm, starred, hasThumb, kind
    }

    init(
        mountId: String?,
        name: String,
        relPath: String,
        isDir: Bool,
        size: Int64,
        modTime: String?,
        perm: String? = nil,
        starred: Bool = false,
        hasThumb: Bool = false,
        kind: String? = nil
    ) {
        self.mountId = mountId
        self.name = name
        self.relPath = relPath
        self.isDir = isDir
        self.size = size
        self.modTime = modTime
        self.perm = perm
        self.starred = starred
        self.hasThumb = hasThumb
        self.kind = kind
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if let intM = try? c.decode(Int.self, forKey: .mountId) {
            mountId = String(intM)
        } else {
            mountId = try? c.decode(String.self, forKey: .mountId)
        }
        name = (try? c.decode(String.self, forKey: .name)) ?? ""
        relPath = (try? c.decode(String.self, forKey: .relPath)) ?? name
        isDir = (try? c.decode(Bool.self, forKey: .isDir)) ?? false
        size = (try? c.decode(Int64.self, forKey: .size)) ?? 0
        modTime = try? c.decode(String.self, forKey: .modTime)
        perm = try? c.decode(String.self, forKey: .perm)
        starred = (try? c.decode(Bool.self, forKey: .starred)) ?? false
        hasThumb = (try? c.decode(Bool.self, forKey: .hasThumb)) ?? false
        kind = try? c.decode(String.self, forKey: .kind)
    }

    var fileExtension: String {
        (name as NSString).pathExtension.lowercased()
    }

    var badgeText: String {
        if isDir { return "DIR" }
        let ext = fileExtension
        return ext.isEmpty ? "FILE" : String(ext.prefix(4)).uppercased()
    }

    func withMount(_ fallbackMountId: String) -> FileItem {
        if let mountId, !mountId.isEmpty { return self }
        return FileItem(
            mountId: fallbackMountId,
            name: name,
            relPath: relPath,
            isDir: isDir,
            size: size,
            modTime: modTime,
            perm: perm,
            starred: starred,
            hasThumb: hasThumb,
            kind: kind
        )
    }
}

struct FilesPageResponse: Codable {
    let items: [FileItem]?
    let access: String?
    let hasMore: Bool?
    let nextOffset: Int?
}

struct FileListResponse: Codable {
    let items: [FileItem]?
}

struct FileTextContentResponse: Codable {
    let content: String
    let size: Int64?
    let modTime: String?
    let encoding: String?
    let encodingLabel: String?
}

struct ShareItem: Codable, Identifiable {
    let id: String
    let name: String?
    let relPath: String?
    let token: String?
    let url: String?
    let hasPassword: Bool?
    let allowDownload: Bool?
    let collect: Bool?
    let paused: Bool?
    let views: Int?
    let downloads: Int?
    let expiresAt: String?

    enum CodingKeys: String, CodingKey {
        case id, name, relPath, token, url, hasPassword, allowDownload, collect, paused, views, downloads, expiresAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if let intId = try? c.decode(Int.self, forKey: .id) {
            id = String(intId)
        } else {
            id = (try? c.decode(String.self, forKey: .id)) ?? UUID().uuidString
        }
        name = try? c.decode(String.self, forKey: .name)
        relPath = try? c.decode(String.self, forKey: .relPath)
        token = try? c.decode(String.self, forKey: .token)
        url = try? c.decode(String.self, forKey: .url)
        hasPassword = try? c.decode(Bool.self, forKey: .hasPassword)
        allowDownload = try? c.decode(Bool.self, forKey: .allowDownload)
        collect = try? c.decode(Bool.self, forKey: .collect)
        paused = try? c.decode(Bool.self, forKey: .paused)
        views = try? c.decode(Int.self, forKey: .views)
        downloads = try? c.decode(Int.self, forKey: .downloads)
        expiresAt = try? c.decode(String.self, forKey: .expiresAt)
    }

    var displayName: String {
        if let name, !name.isEmpty { return name }
        if let relPath, !relPath.isEmpty { return relPath }
        return "分享 #\(id)"
    }
}

struct SharesResponse: Codable {
    let shares: [ShareItem]?
}

struct CreateShareResponse: Codable {
    let share: ShareItem
}

struct TrashItem: Codable, Identifiable {
    let id: String
    let name: String?
    let originalPath: String?
    let mountName: String?
    let size: Int64?
    let deletedAt: String?

    enum CodingKeys: String, CodingKey {
        case id, name, originalPath, mountName, size, deletedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if let intId = try? c.decode(Int.self, forKey: .id) {
            id = String(intId)
        } else {
            id = (try? c.decode(String.self, forKey: .id)) ?? UUID().uuidString
        }
        name = try? c.decode(String.self, forKey: .name)
        originalPath = try? c.decode(String.self, forKey: .originalPath)
        mountName = try? c.decode(String.self, forKey: .mountName)
        size = try? c.decode(Int64.self, forKey: .size)
        deletedAt = try? c.decode(String.self, forKey: .deletedAt)
    }

    var displayName: String { name ?? originalPath ?? "已删除项" }
}

struct TrashResponse: Codable {
    let items: [TrashItem]?
}

struct UploadInitResponse: Codable {
    struct Session: Codable {
        let uploadId: String
        let totalChunks: Int
    }
    let session: Session
    let uploadedChunks: [Int]?
}

// MARK: - Docker & Compose Stacks

private func decodeLossyInt64<K: CodingKey>(from container: KeyedDecodingContainer<K>, forKey key: K) -> Int64? {
    if let exact = try? container.decodeIfPresent(Int64.self, forKey: key) {
        return exact
    }
    if let dbl = try? container.decodeIfPresent(Double.self, forKey: key), dbl.isFinite {
        return Int64(dbl.rounded())
    }
    return nil
}

struct DockerWorkspaceInfo: Codable {
    let name: String?
    let version: String?
    let os: String?
    let arch: String?
    let cpus: Int?
    let totalMemory: Int64?
    let usedMemory: Int64?
    let cpu: Double?
    let connected: Bool?
    let error: String?
    let uptime: String?

    enum CodingKeys: String, CodingKey {
        case name, version, os, arch, cpus, totalMemory, usedMemory, cpu, connected, error, uptime
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try? c.decodeIfPresent(String.self, forKey: .name)
        version = try? c.decodeIfPresent(String.self, forKey: .version)
        os = try? c.decodeIfPresent(String.self, forKey: .os)
        arch = try? c.decodeIfPresent(String.self, forKey: .arch)
        cpus = try? c.decodeIfPresent(Int.self, forKey: .cpus)
        totalMemory = decodeLossyInt64(from: c, forKey: .totalMemory)
        usedMemory = decodeLossyInt64(from: c, forKey: .usedMemory)
        cpu = try? c.decodeIfPresent(Double.self, forKey: .cpu)
        connected = try? c.decodeIfPresent(Bool.self, forKey: .connected)
        error = try? c.decodeIfPresent(String.self, forKey: .error)
        uptime = try? c.decodeIfPresent(String.self, forKey: .uptime)
    }
}

struct ContainerPortMapping: Codable, Hashable {
    let hostPort: String?
    let containerPort: String?
    let `protocol`: String?
    let localOnly: Bool?
    let hostIp: String?
}

struct ContainerItem: Codable, Identifiable {
    let id: String
    let name: String
    let image: String
    let stack: String?
    let service: String?
    let state: String
    let status: String
    let ports: String?
    let portMappings: [ContainerPortMapping]?
    let cpu: Double?
    let memory: Double? // MiB

    var isRunning: Bool { state == "running" }

    var openablePorts: [String] {
        var result: [String] = []
        for m in portMappings ?? [] {
            guard m.localOnly != true,
                  let hp = m.hostPort, !hp.isEmpty,
                  (m.protocol ?? "tcp").lowercased() == "tcp" else { continue }
            if !result.contains(hp) { result.append(hp) }
        }
        return result
    }
}

struct StackItem: Codable, Identifiable {
    var id: String { name }
    let name: String
    let status: String?
    let running: Int?
    let services: Int?
    let cpu: Double?
    let memory: Double? // MiB
    let ports: [String]?
    let updateAvailable: Bool?
    let description: String?

    var isRunning: Bool { status == "running" }
}

struct DockerImageItem: Codable, Identifiable {
    let id: String
    let repository: String?
    let tag: String?
    let size: Int64?
    let inUse: Bool?

    enum CodingKeys: String, CodingKey {
        case id, repository, tag, size, inUse
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decode(String.self, forKey: .id)) ?? UUID().uuidString
        repository = try? c.decodeIfPresent(String.self, forKey: .repository)
        tag = try? c.decodeIfPresent(String.self, forKey: .tag)
        size = decodeLossyInt64(from: c, forKey: .size)
        inUse = try? c.decodeIfPresent(Bool.self, forKey: .inUse)
    }
}

struct DockerVolumeItem: Codable, Identifiable {
    var id: String { name }
    let name: String
    let driver: String?
    let inUse: Bool?
}

struct DockerNetworkItem: Codable, Identifiable {
    let id: String
    let name: String
    let driver: String?
    let subnet: String?
    let gateway: String?
    let containers: Int?
}

struct DockerStateResponse: Codable {
    let hostIp: String?
    let info: DockerWorkspaceInfo?
    let containers: [ContainerItem]?
    let stacks: [StackItem]?
    let images: [DockerImageItem]?
    let volumes: [DockerVolumeItem]?
    let networks: [DockerNetworkItem]?
}

struct ContainerOutputResponse: Codable {
    let output: String?
}

// MARK: - Metrics, Protection, Tasks, Host System

struct MetricsPoint: Codable, Identifiable {
    var id: Double { at }
    let at: Double
    let cpuPct: Double?
    let memPct: Double?
    let load1: Double?
    let cpuTempC: Double?
    let diskTempC: Double?
    let fan1Rpm: Double?
    let fan2Rpm: Double?
    let netRxBps: Double?
    let netTxBps: Double?
    let diskReadBps: Double?
    let diskWriteBps: Double?
    let diskIops: Double?

    var date: Date {
        Date(timeIntervalSince1970: at > 1e12 ? at / 1000 : at)
    }
}

struct MetricsHistoryResponse: Codable {
    let hours: Int?
    let intervalSec: Int?
    let points: [MetricsPoint]?
}

struct InfraStatus: Codable {
    struct SnapRAID: Codable {
        let installed: Bool?
        let operation: String?
        let ok: Bool?
        let summary: String?
        let updatedAt: String?
    }
    struct Backup: Codable {
        let jobCount: Int?
        let lastOkAt: String?
        let lastStatus: String?
        let overdueCount: Int?
        let unhealthyCount: Int?
        let needsAttention: Bool?
    }
    struct UPS: Codable {
        let enabled: Bool?
        let state: String?
        let chargePct: Double?
        let runtimeSec: Double?
    }
    let snapraid: SnapRAID?
    let backup: Backup?
    let ups: UPS?
}

struct UPSReading: Codable {
    let state: String?
    let statusRaw: String?
    let batteryCharge: Double?
    let batteryRuntimeSec: Double?
    let loadPct: Double?
    let inputVoltage: Double?
    let outputVoltage: Double?
    let batteryVoltage: Double?
    let temperatureC: Double?
    let manufacturer: String?
    let model: String?
    let checkedAt: String?
    let error: String?
}

struct UPSSettings: Codable {
    let enabled: Bool?
    let upsName: String?
    let host: String?
    let port: Int?
    let lowBatteryPct: Int?
    let criticalBatteryPct: Int?
    let autoShutdown: Bool?
}

struct UPSStatusView: Codable {
    let settings: UPSSettings?
    let reading: UPSReading?
    let upscReady: Bool?
    let autoShutdownArmed: Bool?
    let shutdownCountdownSec: Int?
}

struct DataBackupStatus: Codable {
    let resticReady: Bool?
    let resticVersion: String?
    let rcloneReady: Bool?
    let rcloneVersion: String?
    let jobCount: Int?
    let enabledCount: Int?
    let runningJobIds: [String]?
}

struct BackupTargetConfigView: Codable, Equatable {
    let type: String?
    let s3Provider: String?
    let s3Endpoint: String?
    let s3Region: String?
    let s3Bucket: String?
    let s3Prefix: String?
    let s3AccessKey: String?
    let hasS3SecretKey: Bool?
    let sftpHost: String?
    let sftpPort: Int?
    let sftpUser: String?
    let sftpPath: String?
    let sftpKeyPath: String?
    let hasSftpPassword: Bool?
    let restUrl: String?
    let restUsername: String?
    let hasRestPassword: Bool?
    let rcloneBackend: String?
    let rcloneRemote: String?
    let rclonePath: String?
    let webdavUrl: String?
    let webdavVendor: String?
    let webdavUser: String?
    let hasWebdavPassword: Bool?

    var displaySummary: String? {
        switch type {
        case "s3":
            let provider = (s3Provider?.isEmpty == false ? s3Provider! : "S3")
            let bucket = s3Bucket ?? ""
            let prefix = (s3Prefix ?? "").trimmingCharacters(in: CharacterSet(charactersIn: "/"))
            return prefix.isEmpty ? "\(provider) · \(bucket)" : "\(provider) · \(bucket)/\(prefix)"
        case "sftp":
            let user = (sftpUser?.isEmpty == false ? "\(sftpUser!)@" : "")
            let host = sftpHost ?? ""
            let port = (sftpPort ?? 22) != 22 ? ":\(sftpPort!)" : ""
            return "SFTP · \(user)\(host)\(port)\(sftpPath ?? "")"
        case "rest":
            return "REST · \(restUrl ?? "")"
        case "rclone":
            if rcloneBackend == "webdav" {
                return "WebDAV · \(webdavUrl ?? "")"
            }
            let remote = rcloneRemote ?? "rclone"
            let path = rclonePath ?? ""
            return "Rclone · \(remote):\(path)"
        default:
            return nil
        }
    }
}

struct DataBackupJob: Codable, Identifiable {
    let id: String
    let name: String
    let kind: String
    let enabled: Bool?
    let sourcePaths: [String]?
    let target: String?
    let targetConfig: BackupTargetConfigView?
    let schedule: String?
    let nextRunAt: String?
    let running: Bool?
    let lastRunAt: String?
    let lastSuccessAt: String?
    let lastStatus: String?
    let lastSummary: String?
    let lastError: String?
    let overdue: Bool?
    let credentialError: String?
    let verifyFailed: Bool?
    let verifiedAt: String?
    let verifyReport: String?

    var displayTarget: String {
        if let summary = targetConfig?.displaySummary, !summary.isEmpty {
            return summary
        }
        return target ?? "未配置目标"
    }
}

struct DataBackupJobsResponse: Codable {
    let items: [DataBackupJob]?
}

struct DataBackupRunRecord: Codable, Identifiable {
    let id: String
    let jobId: String?
    let jobName: String?
    let kind: String?
    let trigger: String?
    let dryRun: Bool?
    let startedAt: String?
    let finishedAt: String?
    let durationMs: Int?
    let status: String?
    let summary: String?
    let error: String?
}

struct DataBackupHistoryResponse: Codable {
    let items: [DataBackupRunRecord]?
}

// MARK: - USB Copy & External Media

struct USBCopyStatus: Codable {
    let rcloneReady: Bool?
    let rcloneVersion: String?
    let taskCount: Int?
    let runningTaskIds: [String]?
}

struct USBCopyTask: Codable, Identifiable {
    let id: String
    let name: String
    let sourcePath: String
    let targetPath: String
    let syncMode: String
    let conflictPolicy: String?
    let deleteExcluded: Bool?
    let excludes: [String]?
    let sourceReady: Bool?
    let targetReady: Bool?
    let running: Bool?
    let lastRunAt: String?
    let lastStatus: String?
    let lastSummary: String?
    let lastError: String?
    let lastDurationMs: Int?

    var isReady: Bool { sourceReady == true && targetReady == true }
    var isMirrorSync: Bool { syncMode == "sync" }
}

struct USBCopyRunRecord: Codable, Identifiable {
    let id: String
    let taskId: String?
    let taskName: String?
    let sourcePath: String?
    let targetPath: String?
    let syncMode: String?
    let dryRun: Bool?
    let startedAt: String?
    let finishedAt: String?
    let durationMs: Int?
    let status: String?
    let summary: String?
    let error: String?
}

struct USBCopySnapshot: Codable {
    let status: USBCopyStatus?
    let tasks: [USBCopyTask]?
    let history: [USBCopyRunRecord]?
}

struct MediaVolume: Codable, Identifiable {
    let id: String
    let instance: String?
    let disk: String?
    let device: String?
    let name: String?
    let label: String?
    let model: String?
    let fs: String?
    let size: Int64?
    let speed: String?
    let external: Bool?
    let offline: Bool?
    let mounted: Bool?
    let writable: Bool?
    let mountPoint: String?
    let reason: String?
    let warning: String?

    var displayName: String {
        if let label, !label.isEmpty { return label }
        if let name, !name.isEmpty { return name }
        return device ?? disk ?? id
    }
}

struct PendingFileNavigation: Equatable {
    let mountId: String
    let folder: String
    let highlightRelPath: String?
}

struct HostDiskDevice: Codable, Identifiable {
    var id: String { path }
    let name: String
    let path: String
    let model: String?
    let serial: String?
    let kind: String?
    let sizeBytes: Int64?
    let tempC: Double?
    let health: String?
    let powerOnHours: Int?
    let percentUsed: Int?
    let standby: Bool?
    let protected: Bool?
    let idle: Bool?
}

struct HostDiskOverview: Codable {
    let disks: [HostDiskDevice]?
    let smartctlReady: Bool?
    let helperConnected: Bool?
    let notice: String?
}

struct HostNetInterface: Codable, Identifiable {
    var id: String { name }
    let name: String
    let kind: String?
    let state: String?
    let mac: String?
    let speedMbps: Int?
    let ipv4: [String]?
    let ipv6: [String]?
    let gateway: String?
    let defaultRoute: Bool?
}

struct HostNetOverview: Codable {
    let manager: String?
    let interfaces: [HostNetInterface]?
    let defaultGateway: String?
    let dnsServers: [String]?
    let helperConnected: Bool?
}

struct HostSMBShare: Codable, Identifiable {
    var id: String { name }
    let name: String
    let path: String
    let readOnly: Bool?
    let browseable: Bool?
    let validUsers: [String]?
    let comment: String?
    let sessions: Int?
}

struct HostSMBSession: Codable, Identifiable {
    var id: String { pid }
    let pid: String
    let username: String
    let machine: String
    let share: String?
    let protocolVersion: String?

    enum CodingKeys: String, CodingKey {
        case pid, username, machine, share
        case protocolVersion = "protocol"
    }
}

struct HostSMBStatus: Codable {
    struct Config: Codable {
        let shares: [HostSMBShare]?
    }
    let serviceActive: Bool?
    let hostAddress: String?
    let config: Config?
    let sessions: [HostSMBSession]?
}

struct HostSystemGeneration: Codable, Identifiable {
    var id: Int { number }
    let number: Int
    let date: String?
    let nixosVersion: String?
    let kernelVersion: String?
    let current: Bool?
}

struct HostSystemJobState: Codable {
    let id: String?
    let mode: String?
    let status: String?
    let stage: String?
    let error: String?
    let targetGen: Int?
    let diffSummary: String?
}

struct HostSystemPowerState: Codable {
    let pending: Bool?
    let action: String?
    let executeAtUnix: Double?
    let remainingSec: Int?
}

struct HostSystemOverview: Codable {
    let hostname: String?
    let nixosVersion: String?
    let kernelVersion: String?
    let uptimeSec: Int?
    let activeGen: Int?
    let rootTotalBytes: Int64?
    let rootUsedBytes: Int64?
    let rootFreeBytes: Int64?
    let generations: [HostSystemGeneration]?
    let job: HostSystemJobState?
    let power: HostSystemPowerState?
    let helperConnected: Bool?
    let actionReady: Bool?
}

struct WorkspaceTask: Codable, Identifiable {
    let id: String
    let source: String?
    let type: String?
    let title: String
    let status: String
    let createdAt: String?
    let finishedAt: String?
    let progress: Double?
    let doneBytes: Int64?
    let totalBytes: Int64?
    let speedBps: Double?
    let output: String?
    let canCancel: Bool?
    let canPause: Bool?
    let paused: Bool?
    let canRetry: Bool?
    let itemCount: Int?
    let doneItems: Int?

    var isActive: Bool { status == "queued" || status == "running" }
}

struct LogEntry: Codable, Identifiable {
    let id: String
    let timestamp: String?
    let component: String?
    let component_label: String?
    let level: String?
    let tag: String?
    let message: String?
    let detail: String?
}

struct LogsResponse: Codable {
    let entries: [LogEntry]?
}
