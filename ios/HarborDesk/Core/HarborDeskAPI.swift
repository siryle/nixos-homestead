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
    private let tokenLock = NSLock()
    private var sessionToken: String?

    private static func makeDecoder() -> JSONDecoder {
        JSONDecoder()
    }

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
        config.urlCache = nil
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        self.session = URLSession(configuration: config, delegate: RedirectStrippingDelegate.shared, delegateQueue: nil)

        let dlConfig = URLSessionConfiguration.default
        dlConfig.httpCookieStorage = storage
        dlConfig.httpShouldSetCookies = true
        dlConfig.httpCookieAcceptPolicy = .always
        dlConfig.httpMaximumConnectionsPerHost = 4
        dlConfig.timeoutIntervalForRequest = 30
        dlConfig.timeoutIntervalForResource = 1800
        dlConfig.urlCache = nil
        dlConfig.requestCachePolicy = .reloadIgnoringLocalCacheData
        self.downloadSession = URLSession(configuration: dlConfig, delegate: RedirectStrippingDelegate.shared, delegateQueue: nil)

        let sseConfig = URLSessionConfiguration.default
        sseConfig.httpCookieStorage = storage
        sseConfig.httpShouldSetCookies = true
        sseConfig.httpCookieAcceptPolicy = .always
        sseConfig.httpMaximumConnectionsPerHost = 2
        sseConfig.timeoutIntervalForRequest = 3600
        sseConfig.timeoutIntervalForResource = 86400
        sseConfig.urlCache = nil
        self.sseSession = URLSession(configuration: sseConfig, delegate: RedirectStrippingDelegate.shared, delegateQueue: nil)
    }

    func invalidateSessions() {
        session.invalidateAndCancel()
        downloadSession.invalidateAndCancel()
        sseSession.invalidateAndCancel()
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

    private static let pathSegmentAllowed: CharacterSet = {
        var set = CharacterSet.urlPathAllowed
        set.remove(charactersIn: "/?&#%")
        return set
    }()

    static func encodePathSegment(_ raw: String) -> String {
        raw.addingPercentEncoding(withAllowedCharacters: pathSegmentAllowed) ?? raw
    }

    func makeURL(path: String, query: [URLQueryItem] = [], isAlreadyEncoded: Bool = false) throws -> URL {
        let cleanPath = path.hasPrefix("/") ? path : "/\(path)"
        guard var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            throw HarborDeskAPIError.invalidURL
        }
        if isAlreadyEncoded {
            comps.percentEncodedPath = cleanPath
        } else {
            comps.path = cleanPath
        }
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
        contentType: String? = "application/json",
        isAlreadyEncoded: Bool = false
    ) async throws -> (Data, HTTPURLResponse) {
        let url = try makeURL(path: path, query: query, isAlreadyEncoded: isAlreadyEncoded)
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
        let errPayload = try? Self.makeDecoder().decode(APIErrorPayload.self, from: data)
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
        body: [String: Any]? = nil,
        isAlreadyEncoded: Bool = false
    ) async throws -> T {
        let encoded = try body.map { try JSONSerialization.data(withJSONObject: $0) }
        let (data, _) = try await send(path: path, method: method, query: query, body: encoded, isAlreadyEncoded: isAlreadyEncoded)
        return try Self.makeDecoder().decode(T.self, from: data)
    }

    private func requestVoid(
        path: String,
        method: String = "POST",
        query: [URLQueryItem] = [],
        body: [String: Any]? = nil,
        isAlreadyEncoded: Bool = false
    ) async throws {
        let encoded = try body.map { try JSONSerialization.data(withJSONObject: $0) }
        _ = try await send(path: path, method: method, query: query, body: encoded, isAlreadyEncoded: isAlreadyEncoded)
    }

    // MARK: - Auth & Core

    func push(_ token: String, enabled: Bool) async throws {
        try await requestVoid(path: "/api/host/nas/personal", body: ["Action": enabled ? "registerPush" : "unregisterPush", "Value": token])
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

    func fetchFiles(mountId: String, path: String, showHidden: Bool = false) async throws -> (items: [FileItem], access: String?) {
        var all: [FileItem] = []
        var offset = 0
        var resolvedAccess: String?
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
            if resolvedAccess == nil, let acc = page.access, !acc.isEmpty {
                resolvedAccess = acc
            }
            all.append(contentsOf: (page.items ?? []).map { $0.withMount(mountId) })
            if page.hasMore != true { break }
            let next = page.nextOffset ?? 0
            if next <= offset { break }
            offset = next
        }
        return (all, resolvedAccess)
    }

    func fetchFavorites() async throws -> [FileItem] {
        let res = try await requestJSON(FileListResponse.self, path: "/api/favorites")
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
        let enc = Self.encodePathSegment(id)
        try await requestVoid(path: "/api/shares/\(enc)", method: "DELETE", isAlreadyEncoded: true)
    }

    func restoreTrashItem(id: String) async throws {
        let enc = Self.encodePathSegment(id)
        try await requestVoid(path: "/api/trash/\(enc)/restore", method: "POST", isAlreadyEncoded: true)
    }

    func purgeTrashItem(id: String) async throws {
        let enc = Self.encodePathSegment(id)
        try await requestVoid(path: "/api/trash/\(enc)", method: "DELETE", isAlreadyEncoded: true)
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

    func mediaStreamRequest(mountId: String, relPath: String, kind: String) throws -> (url: URL, headers: [String: String]) {
        let route: String
        switch kind {
        case "video": route = "/api/files/video"
        case "audio": route = "/api/files/audio"
        default: route = "/api/files/raw"
        }
        let url = try makeURL(
            path: route,
            query: [
                URLQueryItem(name: "mountId", value: mountId),
                URLQueryItem(name: "path", value: relPath)
            ]
        )
        var headers: [String: String] = [:]
        if let token = currentSessionCookieValue(), !token.isEmpty {
            headers["Authorization"] = "Bearer \(token)"
            headers["Cookie"] = "harbordesk_session=\(token)"
        }
        return (url, headers)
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

        let tempURL = FileManager.default.temporaryDirectory.appendingPathComponent("hd-dl-\(UUID().uuidString)")
        FileManager.default.createFile(atPath: tempURL.path, contents: nil)
        defer {
            if FileManager.default.fileExists(atPath: tempURL.path) {
                try? FileManager.default.removeItem(at: tempURL)
            }
        }
        let handle = try FileHandle(forWritingTo: tempURL)
        var received: Int64 = 0
        let totalExpected = http.expectedContentLength > 0 ? http.expectedContentLength : sizeHint
        var chunk = Data()
        chunk.reserveCapacity(65536)
        var lastReportAt = Date.distantPast
        do {
            for try await byte in bytes {
                chunk.append(byte)
                if chunk.count >= 65536 {
                    try Task.checkCancellation()
                    try handle.write(contentsOf: chunk)
                    received += Int64(chunk.count)
                    chunk.removeAll(keepingCapacity: true)
                    let now = Date()
                    if now.timeIntervalSince(lastReportAt) >= 0.12 {
                        lastReportAt = now
                        await onProgress?(received, max(received, totalExpected))
                    }
                }
            }
            if !chunk.isEmpty {
                try Task.checkCancellation()
                try handle.write(contentsOf: chunk)
                received += Int64(chunk.count)
                chunk.removeAll(keepingCapacity: false)
            }
            try handle.close()
        } catch {
            try? handle.close()
            throw error
        }

        try Task.checkCancellation()
        if http.expectedContentLength >= 0 && http.expectedContentLength != received {
            throw HarborDeskAPIError.serverError(status: 0, message: "文件下载不完整，请重试")
        }
        if http.expectedContentLength < 0 && sizeHint > 0 && sizeHint != received {
            throw HarborDeskAPIError.serverError(status: 0, message: "文件下载不完整，请重试")
        }
        try FileManager.default.createDirectory(at: itemDir, withIntermediateDirectories: true)
        try? FileManager.default.removeItem(at: dest)
        try FileManager.default.moveItem(at: tempURL, to: dest)
        await onProgress?(received, max(received, totalExpected))
        return dest
    }

    private static let previewDirectory = FileManager.default.temporaryDirectory.appendingPathComponent("HarborDeskPreview", isDirectory: true)

    static func clearPreviewCache() {
        try? FileManager.default.removeItem(at: previewDirectory)
    }

    static func clearUploadResumeKeys() {
        let defaults = UserDefaults.standard
        for key in defaults.dictionaryRepresentation().keys where key.hasPrefix("hd.upload.") {
            defaults.removeObject(forKey: key)
        }
    }

    private static func prunePreviewCache() {
        let fm = FileManager.default
        guard let dirs = try? fm.contentsOfDirectory(at: previewDirectory, includingPropertiesForKeys: [.contentModificationDateKey]) else { return }
        let entries = dirs.map { ($0, (try? $0.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast) }
        var used = 0
        for (dir, date) in entries.sorted(by: { $0.1 > $1.1 }) {
            guard let files = try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: [.fileSizeKey]) else { continue }
            if date.timeIntervalSinceNow < -86400 {
                try? fm.removeItem(at: dir)
                continue
            }
            var dirSize = 0
            for file in files { dirSize += (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0 }
            if used + dirSize > 512 * 1024 * 1024 {
                try? fm.removeItem(at: dir)
            } else {
                used += dirSize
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
        while true {
            try Task.checkCancellation()
            let done: Bool = try autoreleasepool {
                guard let block = try file.read(upToCount: chunkSize), !block.isEmpty else { return true }
                digest.update(data: block)
                return false
            }
            if done { break }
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
                    let part = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
                    try autoreleasepool {
                        let slice = try file.read(upToCount: max(1, length)) ?? Data()
                        guard slice.count == length else { throw URLError(.cannotReadFromFile) }
                        try slice.write(to: part)
                    }
                    var req = URLRequest(url: try makeURL(path: "/api/upload/chunk/\(uploadId)/\(i)"))
                    req.httpMethod = "PUT"
                    req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
                    applyAuthHeaders(to: &req)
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

    func fetchDockerState(fresh: Bool = false) async throws -> DockerStateResponse {
        let query = fresh ? [URLQueryItem(name: "fresh", value: "1")] : []
        return try await requestJSON(DockerStateResponse.self, path: "/api/docker/state", query: query)
    }

    func containerAction(id: String, action: String) async throws {
        let enc = Self.encodePathSegment(id)
        try await requestVoid(
            path: "/api/docker/containers/\(enc)/\(action)",
            method: "POST",
            body: ["confirm": id],
            isAlreadyEncoded: true
        )
    }

    func fetchContainerLogs(id: String) async throws -> String {
        let enc = Self.encodePathSegment(id)
        let res = try await requestJSON(ContainerOutputResponse.self, path: "/api/docker/containers/\(enc)/logs", isAlreadyEncoded: true)
        return res.output ?? ""
    }

    func stackAction(name: String, action: String) async throws {
        let enc = Self.encodePathSegment(name)
        let body: [String: Any] = (action == "stop" || action == "deactivate" || action == "delete") ? ["confirm": name] : [:]
        try await requestVoid(
            path: "/api/docker/stacks/\(enc)/\(action)",
            method: "POST",
            body: body,
            isAlreadyEncoded: true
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
        let enc = Self.encodePathSegment(id)
        try await requestVoid(
            path: "/api/harbordesk/data-backups/jobs/\(enc)/run",
            method: "POST",
            query: [URLQueryItem(name: "async", value: "1")],
            body: [:],
            isAlreadyEncoded: true
        )
    }

    func verifyDataBackupJob(id: String, sample: Bool = true) async throws {
        let enc = Self.encodePathSegment(id)
        var query = [URLQueryItem(name: "async", value: "1")]
        if sample {
            query.append(URLQueryItem(name: "sample", value: "1"))
        }
        try await requestVoid(
            path: "/api/harbordesk/data-backups/jobs/\(enc)/check",
            method: "POST",
            query: query,
            body: [:],
            isAlreadyEncoded: true
        )
    }

    // MARK: - USB Copy & External Media

    func fetchUSBCopySnapshot() async throws -> USBCopySnapshot {
        try await requestJSON(USBCopySnapshot.self, path: "/api/harbordesk/usb-copy")
    }

    func runUSBCopyTask(id: String, dryRun: Bool = false) async throws {
        let enc = Self.encodePathSegment(id)
        try await requestVoid(
            path: "/api/harbordesk/usb-copy/tasks/\(enc)/run",
            method: "POST",
            query: [URLQueryItem(name: "async", value: "1")],
            body: ["dryRun": dryRun],
            isAlreadyEncoded: true
        )
    }

    func fetchMediaVolumes() async throws -> [MediaVolume] {
        try await requestJSON([MediaVolume].self, path: "/api/host/disks/media")
    }

    func ejectMediaVolume(id: String, instance: String?) async throws {
        var body: [String: Any] = ["action": "eject", "id": id]
        if let instance, !instance.isEmpty {
            body["instance"] = instance
        }
        try await requestVoid(
            path: "/api/host/disks/media",
            method: "POST",
            body: body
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
        try await requestVoid(path: "/api/harbordesk/restart", method: "POST", body: ["confirm": "RESTART"])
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
        let dec = Self.makeDecoder()
        if let arr = try? dec.decode([WorkspaceTask].self, from: data) {
            return arr
        }
        struct TasksWrap: Decodable { let items: [WorkspaceTask]?; let tasks: [WorkspaceTask]? }
        let w = try dec.decode(TasksWrap.self, from: data)
        return w.items ?? w.tasks ?? []
    }

    func controlTask(id: String, action: String) async throws {
        let enc = Self.encodePathSegment(id)
        try await requestVoid(path: "/api/harbordesk/tasks/\(enc)/\(action)", method: "POST", body: [:], isAlreadyEncoded: true)
    }

    func cancelTask(id: String) async throws {
        let enc = Self.encodePathSegment(id)
        try await requestVoid(path: "/api/harbordesk/tasks/\(enc)/cancel", method: "POST", body: [:], isAlreadyEncoded: true)
    }

    /// Streams live WorkspaceTask arrays from `/api/harbordesk/tasks/stream` (SSE).
    /// Reads raw bytes instead of `bytes.lines` because Apple's AsyncLineSequence skips empty lines.
    func streamTasks(onUnauthorized: (@Sendable () async -> Void)? = nil) -> AsyncStream<[WorkspaceTask]> {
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
                    guard let http = response as? HTTPURLResponse else {
                        continuation.finish()
                        return
                    }
                    if http.statusCode == 401 {
                        await onUnauthorized?()
                        continuation.finish()
                        return
                    }
                    guard (200..<300).contains(http.statusCode) else {
                        continuation.finish()
                        return
                    }
                    var currentEvent = ""
                    var dataLines: [String] = []
                    var lineBuffer = Data()
                    lineBuffer.reserveCapacity(4096)

                    func processLine(_ raw: String) {
                        let line = raw.hasSuffix("\r") ? String(raw.dropLast()) : raw
                        if line.hasPrefix("event:") {
                            currentEvent = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
                        } else if line.hasPrefix("data:") {
                            dataLines.append(line.dropFirst(5).trimmingCharacters(in: .whitespaces))
                        } else if line.isEmpty {
                            if (currentEvent.isEmpty || currentEvent == "tasks"), !dataLines.isEmpty {
                                let payload = dataLines.joined(separator: "\n")
                                if let rawData = payload.data(using: .utf8),
                                   let decoded = try? Self.makeDecoder().decode([WorkspaceTask].self, from: rawData) {
                                    continuation.yield(decoded)
                                }
                            }
                            currentEvent = ""
                            dataLines.removeAll(keepingCapacity: true)
                        }
                    }

                    for try await byte in bytes {
                        if Task.isCancelled { break }
                        if byte == 0x0A {
                            let str = String(decoding: lineBuffer, as: UTF8.self)
                            lineBuffer.removeAll(keepingCapacity: true)
                            processLine(str)
                        } else {
                            if lineBuffer.count < 2 * 1024 * 1024 {
                                lineBuffer.append(byte)
                            }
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

private func isSameOrigin(_ a: URL?, _ b: URL?) -> Bool {
    guard let a, let b else { return false }
    let s1 = a.scheme?.lowercased() ?? ""
    let s2 = b.scheme?.lowercased() ?? ""
    let h1 = a.host?.lowercased() ?? ""
    let h2 = b.host?.lowercased() ?? ""
    let p1 = a.port ?? (s1 == "https" ? 443 : 80)
    let p2 = b.port ?? (s2 == "https" ? 443 : 80)
    return s1 == s2 && h1 == h2 && p1 == p2
}

private final class RedirectStrippingDelegate: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    static let shared = RedirectStrippingDelegate()

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        var next = request
        if !isSameOrigin(task.originalRequest?.url, request.url) {
            next.setValue(nil, forHTTPHeaderField: "Cookie")
            next.setValue(nil, forHTTPHeaderField: "Authorization")
        }
        completionHandler(next)
    }
}

// One session for the app. iOS can finish the current file-backed request while suspended.
private final class ChunkTransfer: NSObject, URLSessionTaskDelegate, URLSessionDataDelegate, @unchecked Sendable {
    static let shared = ChunkTransfer()
    private let lock = NSLock()
    private var waiting: [Int: CheckedContinuation<Void, Error>] = [:]
    private var responseBodies: [Int: Data] = [:]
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
                    lock.withLock {
                        responseBodies.removeValue(forKey: task.taskIdentifier)
                        return waiting.removeValue(forKey: task.taskIdentifier)
                    }?.resume(throwing: CancellationError())
                    task.cancel()
                } else { task.resume() }
            }
        } onCancel: { task.cancel() }
    }

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        var next = request
        if !isSameOrigin(task.originalRequest?.url, request.url) {
            next.setValue(nil, forHTTPHeaderField: "Cookie")
            next.setValue(nil, forHTTPHeaderField: "Authorization")
        }
        completionHandler(next)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        lock.withLock {
            var buf = responseBodies[dataTask.taskIdentifier] ?? Data()
            if buf.count < 8192 {
                buf.append(data.prefix(8192 - buf.count))
                responseBodies[dataTask.taskIdentifier] = buf
            }
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        let (cont, body) = lock.withLock {
            (waiting.removeValue(forKey: task.taskIdentifier), responseBodies.removeValue(forKey: task.taskIdentifier))
        }
        guard let c = cont else { return }
        if let error {
            c.resume(throwing: error)
        } else if let code = (task.response as? HTTPURLResponse)?.statusCode {
            if (200..<300).contains(code) {
                c.resume()
            } else if code == 401 {
                c.resume(throwing: HarborDeskAPIError.unauthorized)
            } else if code == 409 {
                c.resume(throwing: HarborDeskAPIError.conflict)
            } else {
                var detail = "分片上传失败（HTTP \(code)）"
                if let body, !body.isEmpty {
                    if let payload = try? JSONDecoder().decode(APIErrorPayload.self, from: body),
                       let msg = payload.error ?? payload.message, !msg.isEmpty {
                        detail = msg
                    } else if let txt = String(data: body, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines), !txt.isEmpty {
                        detail = String(txt.prefix(200))
                    }
                }
                c.resume(throwing: HarborDeskAPIError.serverError(status: code, message: detail))
            }
        } else {
            c.resume(throwing: URLError(.badServerResponse))
        }
    }

    func urlSession(_ session: URLSession, didBecomeInvalidWithError error: Error?) {
        let pending = lock.withLock { () -> [CheckedContinuation<Void, Error>] in
            let all = Array(waiting.values)
            waiting.removeAll()
            responseBodies.removeAll()
            return all
        }
        let err = error ?? URLError(.cancelled)
        for c in pending {
            c.resume(throwing: err)
        }
    }
}
