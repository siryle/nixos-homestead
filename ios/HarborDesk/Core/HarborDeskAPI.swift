import Foundation
import CryptoKit

enum HarborDeskAPIError: LocalizedError {
    case invalidURL
    case unauthorized
    case totpRequired(String)
    case conflict
    case serverError(status: Int, message: String)

    var errorDescription: String? {
        switch self {
        case .invalidURL: return "服务器地址无效，请检查 URL 格式"
        case .unauthorized: return "登录状态已过期，请重新登录"
        case .totpRequired(let msg): return msg
        case .conflict: return "目标路径已存在同名文件"
        case .serverError(_, let msg): return msg
        }
    }
}

private struct APIErrorPayload: Decodable {
    let error: String?
    let message: String?
    let totpRequired: Bool?
}

final class HarborDeskAPI: @unchecked Sendable {
    let baseURL: URL
    let session: URLSession
    private let downloadSession: URLSession
    private let sseSession: URLSession
    private let cookieStorage: HTTPCookieStorage?
    private let decoder: JSONDecoder
    private let tokenLock = NSLock()
    private var sessionToken: String?

    init(baseURL: URL) {
        self.baseURL = baseURL
        let storage = URLSessionConfiguration.ephemeral.httpCookieStorage
        storage?.cookieAcceptPolicy = .always
        self.cookieStorage = storage

        let config = URLSessionConfiguration.default
        config.httpCookieStorage = storage
        config.httpShouldSetCookies = true
        config.httpCookieAcceptPolicy = .always
        config.httpMaximumConnectionsPerHost = 6
        config.timeoutIntervalForRequest = 20
        config.timeoutIntervalForResource = 60
        self.session = URLSession(configuration: config)

        let dlConfig = URLSessionConfiguration.default
        dlConfig.httpCookieStorage = storage
        dlConfig.httpShouldSetCookies = true
        dlConfig.httpCookieAcceptPolicy = .always
        dlConfig.httpMaximumConnectionsPerHost = 4
        dlConfig.timeoutIntervalForRequest = 30
        dlConfig.timeoutIntervalForResource = 300
        dlConfig.requestCachePolicy = .reloadIgnoringLocalCacheData
        self.downloadSession = URLSession(configuration: dlConfig)

        let sseConfig = URLSessionConfiguration.default
        sseConfig.httpCookieStorage = storage
        sseConfig.httpShouldSetCookies = true
        sseConfig.httpCookieAcceptPolicy = .always
        sseConfig.httpMaximumConnectionsPerHost = 2
        sseConfig.timeoutIntervalForRequest = 3600
        sseConfig.timeoutIntervalForResource = 86400
        self.sseSession = URLSession(configuration: sseConfig)

        self.decoder = JSONDecoder()
    }

    func restoreSessionCookie(_ rawValue: String) {
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        tokenLock.withLock { sessionToken = trimmed }
        guard let host = baseURL.host else { return }
        var props: [HTTPCookiePropertyKey: Any] = [
            .domain: host,
            .path: "/",
            .name: "harbordesk_session",
            .value: trimmed
        ]
        if baseURL.scheme?.lowercased() == "https" {
            props[.secure] = "TRUE"
        }
        if let cookie = HTTPCookie(properties: props) {
            cookieStorage?.setCookie(cookie)
        }
    }

    func currentSessionCookieValue() -> String? {
        if let token = tokenLock.withLock({ sessionToken }), !token.isEmpty {
            return token
        }
        return cookieStorage?.cookies(for: baseURL)?
            .first(where: { $0.name == "harbordesk_session" || $0.name == "fileshelf_session" })?
            .value
    }

    func clearCookies() {
        tokenLock.withLock { sessionToken = nil }
        for cookie in cookieStorage?.cookies ?? [] {
            cookieStorage?.deleteCookie(cookie)
        }
    }

    func applyAuthHeaders(to req: inout URLRequest) {
        guard let token = currentSessionCookieValue(), !token.isEmpty else { return }
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        if req.value(forHTTPHeaderField: "Cookie") == nil {
            req.setValue("harbordesk_session=\(token)", forHTTPHeaderField: "Cookie")
        }
    }

    func makeURL(path: String, query: [URLQueryItem] = []) throws -> URL {
        let cleanPath = path.hasPrefix("/") ? path : "/\(path)"
        guard var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            throw HarborDeskAPIError.invalidURL
        }
        comps.path = cleanPath
        if !query.isEmpty {
            comps.queryItems = query
        }
        guard let url = comps.url else { throw HarborDeskAPIError.invalidURL }
        return url
    }

    private func send(
        path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        body: Data? = nil,
        contentType: String? = "application/json"
    ) async throws -> (Data, HTTPURLResponse) {
        let url = try makeURL(path: path, query: query)
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.httpBody = body
        if body != nil, let contentType {
            req.setValue(contentType, forHTTPHeaderField: "Content-Type")
        }
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        applyAuthHeaders(to: &req)

        let (data, response) = try await session.data(for: req)
        guard let http = response as? HTTPURLResponse else {
            throw HarborDeskAPIError.serverError(status: 0, message: "无效的服务器响应")
        }
        if (200..<300).contains(http.statusCode) {
            return (data, http)
        }
        let errPayload = try? decoder.decode(APIErrorPayload.self, from: data)
        let msg = errPayload?.error ?? errPayload?.message ?? String(data: data, encoding: .utf8) ?? "HTTP \(http.statusCode)"
        if errPayload?.totpRequired == true {
            throw HarborDeskAPIError.totpRequired(msg.isEmpty ? "请输入两步验证码" : msg)
        }
        if http.statusCode == 401 {
            throw HarborDeskAPIError.unauthorized
        }
        if http.statusCode == 409 {
            throw HarborDeskAPIError.conflict
        }
        throw HarborDeskAPIError.serverError(status: http.statusCode, message: msg)
    }

    private func requestJSON<T: Decodable>(
        _ type: T.Type,
        path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        body: [String: Any]? = nil
    ) async throws -> T {
        let encoded = try body.map { try JSONSerialization.data(withJSONObject: $0) }
        let (data, _) = try await send(path: path, method: method, query: query, body: encoded)
        return try decoder.decode(T.self, from: data)
    }

    private func requestVoid(
        path: String,
        method: String = "POST",
        query: [URLQueryItem] = [],
        body: [String: Any]? = nil
    ) async throws {
        let encoded = try body.map { try JSONSerialization.data(withJSONObject: $0) }
        _ = try await send(path: path, method: method, query: query, body: encoded)
    }

    // MARK: - Auth & Core

    func fetchSystemInfo() async throws -> SystemInfoResponse {
        try await requestJSON(SystemInfoResponse.self, path: "/api/system/info")
    }

    func fetchStatus() async throws -> SystemStatus {
        try await requestJSON(SystemStatus.self, path: "/api/harbordesk/status")
    }

    func fetchAuthMe() async throws -> AuthUser {
        let wrapped = try await requestJSON(AuthMeWrapper.self, path: "/api/auth/me")
        guard let user = wrapped.resolvedUser else {
            throw HarborDeskAPIError.unauthorized
        }
        return user
    }

    func login(username: String, password: String, totpCode: String? = nil) async throws -> AuthLoginResponse {
        var payload: [String: Any] = ["username": username, "password": password]
        if let totpCode, !totpCode.isEmpty {
            payload["totpCode"] = totpCode
        }
        let res = try await requestJSON(AuthLoginResponse.self, path: "/api/auth/login", method: "POST", body: payload)
        if let token = res.token, !token.isEmpty {
            restoreSessionCookie(token)
        } else if let cookieVal = currentSessionCookieValue() {
            restoreSessionCookie(cookieVal)
        }
        return res
    }

    func logout() async throws {
        try await requestVoid(path: "/api/auth/logout", method: "POST")
        clearCookies()
    }

    func fetchHardware() async throws -> HardwareInfo {
        try await requestJSON(HardwareInfo.self, path: "/api/harbordesk/hardware")
    }

    func fetchInfraStatus() async throws -> InfraStatus {
        try await requestJSON(InfraStatus.self, path: "/api/harbordesk/infra/status")
    }

    func fetchMetricsHistory(hours: Int) async throws -> MetricsHistoryResponse {
        try await requestJSON(
            MetricsHistoryResponse.self,
            path: "/api/harbordesk/metrics/history",
            query: [URLQueryItem(name: "hours", value: "\(hours)")]
        )
    }

    // MARK: - Files & Storage

    func fetchMounts() async throws -> [MountItem] {
        let res = try await requestJSON(MountsResponse.self, path: "/api/mounts")
        return res.mounts ?? []
    }

    func fetchFiles(mountId: String, path: String, showHidden: Bool = false) async throws -> [FileItem] {
        var all: [FileItem] = []
        var offset = 0
        for _ in 0..<25 {
            var q = [
                URLQueryItem(name: "mountId", value: mountId),
                URLQueryItem(name: "path", value: path),
                URLQueryItem(name: "offset", value: "\(offset)"),
                URLQueryItem(name: "limit", value: "200")
            ]
            if showHidden {
                q.append(URLQueryItem(name: "hidden", value: "1"))
            }
            let page = try await requestJSON(FilesPageResponse.self, path: "/api/files", query: q)
            all.append(contentsOf: (page.items ?? []).map { $0.withMount(mountId) })
            if page.hasMore != true { break }
            let next = page.nextOffset ?? 0
            if next <= offset { break }
            offset = next
        }
        return all
    }

    func fetchFavorites() async throws -> [FileItem] {
        let res = try await requestJSON(FileListResponse.self, path: "/api/favorites")
        return res.items ?? []
    }

    func fetchRecentFiles() async throws -> [FileItem] {
        let res = try await requestJSON(FileListResponse.self, path: "/api/recent")
        return res.items ?? []
    }

    func fetchShares() async throws -> [ShareItem] {
        let res = try await requestJSON(SharesResponse.self, path: "/api/shares")
        return res.shares ?? []
    }

    func fetchTrash() async throws -> [TrashItem] {
        let res = try await requestJSON(TrashResponse.self, path: "/api/trash")
        return res.items ?? []
    }

    func searchFiles(query: String, mountId: String = "0") async throws -> [FileItem] {
        let res = try await requestJSON(
            FileListResponse.self,
            path: "/api/search",
            query: [
                URLQueryItem(name: "q", value: query),
                URLQueryItem(name: "kind", value: "all"),
                URLQueryItem(name: "mountId", value: mountId)
            ]
        )
        return res.items ?? []
    }

    func toggleFavorite(mountId: String, path: String) async throws {
        try await requestVoid(
            path: "/api/favorites/toggle",
            method: "POST",
            body: ["mountId": Int(mountId) ?? 0, "path": path]
        )
    }

    func createFolder(mountId: String, folder: String, name: String) async throws {
        try await requestVoid(
            path: "/api/files/mkdir",
            method: "POST",
            body: ["mountId": Int(mountId) ?? 0, "path": folder, "name": name]
        )
    }

    func renameFile(mountId: String, path: String, newName: String) async throws {
        try await requestVoid(
            path: "/api/files/rename",
            method: "POST",
            body: ["mountId": Int(mountId) ?? 0, "path": path, "newName": newName]
        )
    }

    func deleteFile(mountId: String, path: String, permanent: Bool = false) async throws {
        try await requestVoid(
            path: "/api/files/delete",
            method: "POST",
            body: ["mountId": Int(mountId) ?? 0, "paths": [path], "permanent": permanent]
        )
    }

    func createShare(mountId: String, path: String, password: String = "", expireHours: Int = 168) async throws -> String {
        let res = try await requestJSON(
            CreateShareResponse.self,
            path: "/api/shares",
            method: "POST",
            body: [
                "mountId": Int(mountId) ?? 0,
                "path": path,
                "password": password,
                "expireHours": expireHours,
                "allowDownload": true
            ]
        )
        guard let link = shareLink(res.share) else { throw HarborDeskAPIError.invalidURL }
        return link
    }

    func shareLink(_ share: ShareItem) -> String? {
        if let rawUrl = share.url, !rawUrl.isEmpty {
            if rawUrl.hasPrefix("http://") || rawUrl.hasPrefix("https://") {
                return rawUrl
            }
            return baseURL.absoluteString + (rawUrl.hasPrefix("/") ? rawUrl : "/\(rawUrl)")
        }
        if let token = share.token, !token.isEmpty {
            return "\(baseURL.absoluteString)/s/\(token)"
        }
        return nil
    }

    func deleteShare(id: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(path: "/api/shares/\(enc)", method: "DELETE")
    }

    func restoreTrashItem(id: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(path: "/api/trash/\(enc)/restore", method: "POST")
    }

    func purgeTrashItem(id: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(path: "/api/trash/\(enc)", method: "DELETE")
    }

    func fetchThumbnailData(mountId: String, path: String) async throws -> Data {
        let (data, _) = try await send(
            path: "/api/files/thumb",
            query: [
                URLQueryItem(name: "mountId", value: mountId),
                URLQueryItem(name: "path", value: path)
            ]
        )
        return data
    }

    func fetchTextContent(mountId: String, relPath: String) async throws -> FileTextContentResponse {
        try await requestJSON(
            FileTextContentResponse.self,
            path: "/api/files/content",
            query: [
                URLQueryItem(name: "mountId", value: mountId),
                URLQueryItem(name: "path", value: relPath)
            ]
        )
    }

    func downloadFileForPreview(
        mountId: String,
        relPath: String,
        fileName: String,
        sizeHint: Int64,
        cacheKey: String = "",
        download: Bool = false,
        onProgress: (@MainActor @Sendable (Int64, Int64) -> Void)? = nil
    ) async throws -> URL {
        let baseDir = Self.previewDirectory
        Self.prunePreviewCache()
        let cacheKey = cacheKey.isEmpty ? "" : baseURL.absoluteString + "|" + cacheKey
        let folderKey = cacheKey.isEmpty ? UUID().uuidString : Self.stableCacheFolderName(cacheKey)
        let itemDir = baseDir.appendingPathComponent(folderKey, isDirectory: true)
        let safeName = fileName.replacingOccurrences(of: "/", with: "_")
        guard !safeName.isEmpty, safeName != ".", safeName != ".." else { throw URLError(.badURL) }
        let dest = itemDir.appendingPathComponent(safeName)

        if !cacheKey.isEmpty,
           let attrs = try? FileManager.default.attributesOfItem(atPath: dest.path),
           let cachedSize = attrs[.size] as? Int64,
           cachedSize == sizeHint {
            await onProgress?(cachedSize, cachedSize)
            return dest
        }

        let url = try makeURL(
            path: "/api/files/raw",
            query: [
                URLQueryItem(name: "mountId", value: mountId),
                URLQueryItem(name: "path", value: relPath),
                URLQueryItem(name: "download", value: download ? "1" : "0")
            ]
        )
        var req = URLRequest(url: url)
        req.timeoutInterval = 30
        applyAuthHeaders(to: &req)

        let (bytes, response) = try await downloadSession.bytes(for: req)
        guard let http = response as? HTTPURLResponse else {
            throw HarborDeskAPIError.serverError(status: 0, message: "无效的服务器响应")
        }
        guard (200..<300).contains(http.statusCode) else {
            if http.statusCode == 401 {
                throw HarborDeskAPIError.unauthorized
            }
            throw HarborDeskAPIError.serverError(status: http.statusCode, message: "下载文件失败（HTTP \(http.statusCode)）")
        }

        guard http.statusCode == 200 else { throw URLError(.badServerResponse) }
        let expectedTotal = http.expectedContentLength > 0 ? http.expectedContentLength : sizeHint
        try FileManager.default.createDirectory(at: itemDir, withIntermediateDirectories: true)
        let partURL = itemDir.appendingPathComponent(".\(UUID().uuidString).part")
        FileManager.default.createFile(atPath: partURL.path, contents: nil)
        let handle = try FileHandle(forWritingTo: partURL)
        defer {
            try? handle.close()
            if FileManager.default.fileExists(atPath: partURL.path) {
                try? FileManager.default.removeItem(at: partURL)
            }
        }

        var buffer = Data()
        buffer.reserveCapacity(65536)
        var received: Int64 = 0
        var lastReported: Int64 = 0

        for try await byte in bytes {
            try Task.checkCancellation()
            buffer.append(byte)
            if buffer.count >= 65536 {
                try handle.write(contentsOf: buffer)
                received += Int64(buffer.count)
                buffer.removeAll(keepingCapacity: true)
                if received - lastReported >= 131072 {
                    lastReported = received
                    await onProgress?(received, expectedTotal)
                }
            }
        }
        if !buffer.isEmpty {
            try Task.checkCancellation()
            try handle.write(contentsOf: buffer)
            received += Int64(buffer.count)
        }
        try Task.checkCancellation()
        guard sizeHint == received,
              (http.expectedContentLength < 0 || http.expectedContentLength == received) else {
            throw HarborDeskAPIError.serverError(status: 0, message: "文件下载不完整，请重试")
        }
        try handle.close()
        try? FileManager.default.removeItem(at: dest)
        try FileManager.default.moveItem(at: partURL, to: dest)
        await onProgress?(received, max(received, expectedTotal))
        return dest
    }

    private static let previewDirectory = FileManager.default.temporaryDirectory.appendingPathComponent("HarborDeskPreview", isDirectory: true)

    static func clearPreviewCache() {
        try? FileManager.default.removeItem(at: previewDirectory)
    }

    private static func prunePreviewCache() {
        let fm = FileManager.default
        guard let dirs = try? fm.contentsOfDirectory(at: previewDirectory, includingPropertiesForKeys: [.contentModificationDateKey]) else { return }
        let entries = dirs.map { ($0, (try? $0.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast) }
        var used = 0
        for (dir, date) in entries.sorted(by: { $0.1 > $1.1 }) {
            guard let files = try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: [.fileSizeKey]) else { continue }
            if files.contains(where: { $0.pathExtension == "part" }) && date.timeIntervalSinceNow > -3600 { continue }
            for file in files { used += (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0 }
            if used > 512 * 1024 * 1024 || date.timeIntervalSinceNow < -86400 {
                try? fm.removeItem(at: dir)
            }
        }
    }

    private static func stableCacheFolderName(_ raw: String) -> String {
        SHA256.hash(data: Data(raw.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    func uploadFile(
        mountId: String,
        folder: String,
        fileName: String,
        fileURL: URL,
        profileID: String,
        onProgress: (@MainActor @Sendable (Double) -> Void)? = nil
    ) async throws {
        let chunkSize = 4 * 1024 * 1024
        let cleanFolder = folder.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let targetPath = cleanFolder.isEmpty ? fileName : "\(cleanFolder)/\(fileName)"
        let file = try FileHandle(forReadingFrom: fileURL)
        defer { try? file.close() }
        let size = Int(try file.seekToEnd())
        try file.seek(toOffset: 0)
        var digest = SHA256()
        while let block = try file.read(upToCount: chunkSize), !block.isEmpty {
            try Task.checkCancellation()
            digest.update(data: block)
        }
        let fingerprint = Data(digest.finalize()).base64EncodedString()
        let resumeKey = "hd.upload." + Self.stableCacheFolderName([profileID, baseURL.absoluteString, mountId, targetPath, fingerprint].joined(separator: "|"))
        try Task.checkCancellation()
        let initRes = try await requestJSON(
            UploadInitResponse.self,
            path: "/api/upload/init",
            method: "POST",
            body: [
                "mountId": Int(mountId) ?? 0,
                "path": targetPath,
                "totalSize": size,
                "resumeId": UserDefaults.standard.string(forKey: resumeKey) ?? "",
                "chunkSize": chunkSize
            ]
        )
        let uploadId = initRes.session.uploadId
        UserDefaults.standard.set(uploadId, forKey: resumeKey)
        let totalChunks = max(1, initRes.session.totalChunks)
        let uploaded = Set(initRes.uploadedChunks ?? [])

        do {
            for i in 0..<totalChunks {
                if !uploaded.contains(i) {
                    let start = i * chunkSize
                    try Task.checkCancellation()
                    try file.seek(toOffset: UInt64(start))
                    let length = min(chunkSize, size - start)
                    let slice = try file.read(upToCount: max(1, length)) ?? Data()
                    guard slice.count == length else { throw URLError(.cannotReadFromFile) }
                    var req = URLRequest(url: try makeURL(path: "/api/upload/chunk/\(uploadId)/\(i)"))
                    req.httpMethod = "PUT"
                    req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
                    applyAuthHeaders(to: &req)
                    let part = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
                    try slice.write(to: part)
                    defer { try? FileManager.default.removeItem(at: part) }
                    try await ChunkTransfer.shared.upload(req, from: part)
                }
                await onProgress?(Double(i + 1) / Double(totalChunks) * 0.92)
            }

            try Task.checkCancellation()
            guard try file.seekToEnd() == UInt64(size) else { throw URLError(.cannotReadFromFile) }
            do {
                try await requestVoid(
                    path: "/api/upload/complete",
                    method: "POST",
                    body: ["uploadId": uploadId, "mountId": Int(mountId) ?? 0]
                )
            } catch HarborDeskAPIError.conflict {
                // Auto-rename on conflict for smooth mobile photo/file upload
                try await requestVoid(
                    path: "/api/upload/complete",
                    method: "POST",
                    body: ["uploadId": uploadId, "mountId": Int(mountId) ?? 0, "conflict": "rename"]
                )
            }
        } catch {
            guard Task.isCancelled else { throw error }
            // A canceled task cannot send the DELETE itself. Keep the resume key on network failure.
            let removed = await Task.detached { [self] in
                let response = try? await self.requestJSON([String: Bool].self, path: "/api/upload/\(uploadId)", method: "DELETE")
                return response?["ok"] == true
            }.value
            if removed {
                UserDefaults.standard.removeObject(forKey: resumeKey)
                throw CancellationError()
            }
            throw HarborDeskAPIError.serverError(status: 0, message: "上传已停止，未能确认服务器分片清理，已保留续传记录")
        }
        UserDefaults.standard.removeObject(forKey: resumeKey)
        await onProgress?(1.0)
    }

    // MARK: - Docker & Compose Stacks

    func fetchDockerState() async throws -> DockerStateResponse {
        try await requestJSON(DockerStateResponse.self, path: "/api/docker/state")
    }

    func containerAction(id: String, action: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(
            path: "/api/docker/containers/\(enc)/\(action)",
            method: "POST",
            body: ["confirm": id]
        )
    }

    func fetchContainerLogs(id: String) async throws -> String {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        let res = try await requestJSON(ContainerOutputResponse.self, path: "/api/docker/containers/\(enc)/logs")
        return res.output ?? ""
    }

    func stackAction(name: String, action: String) async throws {
        let enc = name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? name
        let body: [String: Any] = (action == "start" || action == "stop" || action == "deactivate") ? ["confirm": name] : [:]
        try await requestVoid(
            path: "/api/docker/stacks/\(enc)/\(action)",
            method: "POST",
            body: body
        )
    }

    func pruneImages() async throws {
        try await requestVoid(
            path: "/api/docker/images/prune",
            method: "POST",
            body: ["all": false, "confirm": "PRUNE"]
        )
    }

    // MARK: - Host O&M (Disks, Network, SMB, UPS, Backup, Logs, System, Tasks)

    func fetchDisksOverview() async throws -> HostDiskOverview {
        try await requestJSON(HostDiskOverview.self, path: "/api/host/disks/overview")
    }

    func fetchNetworkOverview() async throws -> HostNetOverview {
        try await requestJSON(HostNetOverview.self, path: "/api/host/network/overview")
    }

    func fetchSMBStatus() async throws -> HostSMBStatus {
        try await requestJSON(HostSMBStatus.self, path: "/api/host/smb/status")
    }

    func fetchUPSStatus() async throws -> UPSStatusView {
        try await requestJSON(UPSStatusView.self, path: "/api/harbordesk/ups/status")
    }

    func fetchDataBackupStatus() async throws -> DataBackupStatus {
        try await requestJSON(DataBackupStatus.self, path: "/api/harbordesk/data-backups/status")
    }

    func fetchDataBackupJobs() async throws -> [DataBackupJob] {
        let res = try await requestJSON(DataBackupJobsResponse.self, path: "/api/harbordesk/data-backups/jobs")
        return res.items ?? []
    }

    func fetchDataBackupHistory() async throws -> [DataBackupRunRecord] {
        let res = try await requestJSON(DataBackupHistoryResponse.self, path: "/api/harbordesk/data-backups/history")
        return res.items ?? []
    }

    func runDataBackupJob(id: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(
            path: "/api/harbordesk/data-backups/jobs/\(enc)/run",
            method: "POST",
            query: [URLQueryItem(name: "async", value: "1")],
            body: [:]
        )
    }

    func fetchSystemOverview() async throws -> HostSystemOverview {
        try await requestJSON(HostSystemOverview.self, path: "/api/host/system/overview")
    }

    func sendSystemPower(action: String, confirm: String? = nil) async throws -> HostSystemPowerState {
        var body: [String: Any] = ["action": action]
        if let confirm { body["confirm"] = confirm }
        return try await requestJSON(HostSystemPowerState.self, path: "/api/host/system/power", method: "POST", body: body)
    }

    func restartWorkbench() async throws {
        try await requestVoid(path: "/api/harbordesk/restart", method: "POST", body: [:])
    }

    func fetchLogs(component: String = "", level: String = "", query: String = "") async throws -> [LogEntry] {
        var items = [URLQueryItem(name: "limit", value: "120")]
        if !component.isEmpty { items.append(URLQueryItem(name: "component", value: component)) }
        if !level.isEmpty { items.append(URLQueryItem(name: "level", value: level)) }
        if !query.isEmpty { items.append(URLQueryItem(name: "q", value: query)) }
        let res = try await requestJSON(LogsResponse.self, path: "/api/harbordesk/logs", query: items)
        return res.entries ?? []
    }

    func fetchTasks() async throws -> [WorkspaceTask] {
        let (data, _) = try await send(path: "/api/harbordesk/tasks")
        if let arr = try? decoder.decode([WorkspaceTask].self, from: data) {
            return arr
        }
        struct TasksWrap: Decodable { let items: [WorkspaceTask]?; let tasks: [WorkspaceTask]? }
        let w = try decoder.decode(TasksWrap.self, from: data)
        return w.items ?? w.tasks ?? []
    }

    func controlTask(id: String, action: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(path: "/api/harbordesk/tasks/\(enc)/\(action)", method: "POST", body: [:])
    }

    func cancelTask(id: String) async throws {
        let enc = id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? id
        try await requestVoid(path: "/api/harbordesk/tasks/\(enc)/cancel", method: "POST", body: [:])
    }

    /// Streams live WorkspaceTask arrays from `/api/harbordesk/tasks/stream` (SSE).
    func streamTasks() -> AsyncStream<[WorkspaceTask]> {
        AsyncStream { continuation in
            let task = Task {
                guard let url = try? self.makeURL(path: "/api/harbordesk/tasks/stream") else {
                    continuation.finish()
                    return
                }
                var req = URLRequest(url: url)
                req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
                req.timeoutInterval = 3600
                self.applyAuthHeaders(to: &req)
                do {
                    let (bytes, response) = try await self.sseSession.bytes(for: req)
                    guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
                        continuation.finish()
                        return
                    }
                    var currentEvent = ""
                    var dataLines: [String] = []
                    for try await line in bytes.lines {
                        if Task.isCancelled { break }
                        if line.hasPrefix("event:") {
                            currentEvent = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
                        } else if line.hasPrefix("data:") {
                            dataLines.append(line.dropFirst(5).trimmingCharacters(in: .whitespaces))
                        } else if line.isEmpty {
                            if (currentEvent.isEmpty || currentEvent == "tasks"), !dataLines.isEmpty {
                                let payload = dataLines.joined(separator: "\n")
                                if let raw = payload.data(using: .utf8),
                                   let decoded = try? self.decoder.decode([WorkspaceTask].self, from: raw) {
                                    continuation.yield(decoded)
                                }
                            }
                            currentEvent = ""
                            dataLines.removeAll(keepingCapacity: true)
                        }
                    }
                } catch {
                    // Stream ended or cancelled; caller may retry.
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}
// One session for the app. iOS can finish the current file-backed request while suspended.
private final class ChunkTransfer: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    static let shared = ChunkTransfer()
    private let lock = NSLock()
    private var waiting: [Int: CheckedContinuation<Void, Error>] = [:]
    private var session: URLSession!

    private override init() {
        super.init()
        let config = URLSessionConfiguration.background(withIdentifier: "com.homestead.harbordesk.chunks")
        config.isDiscretionary = false
        config.httpShouldSetCookies = false
        config.timeoutIntervalForResource = 1800
        session = URLSession(configuration: config, delegate: self, delegateQueue: nil)
    }

    func upload(_ request: URLRequest, from file: URL) async throws {
        let task = session.uploadTask(with: request, fromFile: file)
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
                lock.withLock { waiting[task.taskIdentifier] = c }
                if Task.isCancelled {
                    lock.withLock { waiting.removeValue(forKey: task.taskIdentifier) }?.resume(throwing: CancellationError())
                    task.cancel()
                } else { task.resume() }
            }
        } onCancel: { task.cancel() }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard let c = lock.withLock({ waiting.removeValue(forKey: task.taskIdentifier) }) else { return }
        if let error { c.resume(throwing: error) }
        else if let code = (task.response as? HTTPURLResponse)?.statusCode, (200..<300).contains(code) { c.resume() }
        else { c.resume(throwing: URLError(.badServerResponse)) }
    }
}
