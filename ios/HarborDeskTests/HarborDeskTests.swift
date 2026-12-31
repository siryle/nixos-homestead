import XCTest
@testable import HarborDesk

final class HarborDeskTests: XCTestCase {
    func testTaskWireContract() throws {
        let fixture = try XCTUnwrap(Bundle(for: Self.self).url(forResource: "task", withExtension: "json"))
        let task = try JSONDecoder().decode(WorkspaceTask.self, from: Data(contentsOf: fixture))
        XCTAssertEqual(task.title, "复制照片")
        XCTAssertEqual(task.doneItems, 1)
        XCTAssertTrue(task.canPause == true && task.isActive)
    }

    func testProfileIdentity() throws {
        let url = try XCTUnwrap(URL(string: "https://nas.example.com"))
        let normal = ServerProfile.identity(url, "admin")
        XCTAssertEqual(normal, ServerProfile.identity(try XCTUnwrap(URL(string: "https://NAS.example.com:443")), "admin"))
        XCTAssertNotEqual(normal, ServerProfile.identity(try XCTUnwrap(URL(string: "http://nas.example.com:443")), "admin"))
        XCTAssertNotEqual(normal, ServerProfile.identity(try XCTUnwrap(URL(string: "https://nas.example.com:8443")), "admin"))
        XCTAssertNotEqual(normal, ServerProfile.identity(url, "other"))
    }

    func testShareURLPrecedence() throws {
        let api = HarborDeskAPI(baseURL: try XCTUnwrap(URL(string: "http://nas.local")))
        let raw = #"{"id":1,"url":"https://public.example.org:8443/s/abc","token":"abc"}"#
        let share = try JSONDecoder().decode(ShareItem.self, from: Data(raw.utf8))
        XCTAssertEqual(api.shareLink(share), "https://public.example.org:8443/s/abc")
        let created = try JSONDecoder().decode(CreateShareResponse.self, from: Data(#"{"share":{"id":2,"url":"https://public.example.org:8443/s/xyz","token":"xyz"}}"#.utf8))
        XCTAssertEqual(api.shareLink(created.share), "https://public.example.org:8443/s/xyz")
        let relative = try JSONDecoder().decode(ShareItem.self, from: Data(#"{"id":1,"url":"/s/abc"}"#.utf8))
        XCTAssertEqual(api.shareLink(relative), "http://nas.local/s/abc")
    }

    func testDockerFloatMemoryAndBackupOkStatus() throws {
        let json = """
        {
          "hostIp": "10.10.10.10",
          "info": { "connected": true, "cpu": 18.2, "totalMemory": 17179869184.0, "usedMemory": 4595615006.72 },
          "images": [{ "id": "sha256:1", "repository": "alpine", "tag": "latest", "size": 7340032.5, "inUse": true }]
        }
        """.data(using: .utf8)!
        let state = try JSONDecoder().decode(DockerStateResponse.self, from: json)
        XCTAssertEqual(state.info?.usedMemory, 4595615007)
        XCTAssertEqual(state.images?.first?.size, 7340033)

        let api = HarborDeskAPI(baseURL: try XCTUnwrap(URL(string: "http://10.10.10.10")))
        let enc = HarborDeskAPI.encodePathSegment("my stack/v1")
        let url = try api.makeURL(path: "/api/docker/stacks/\(enc)/restart", isAlreadyEncoded: true)
        XCTAssertEqual(url.absoluteString, "http://10.10.10.10/api/docker/stacks/my%20stack%2Fv1/restart")
    }

    func testNormalizeServerURL() {
        XCTAssertEqual(HDFormat.normalizeServerURL("10.10.10.10")?.absoluteString, "http://10.10.10.10")
        XCTAssertEqual(HDFormat.normalizeServerURL("http://10.10.10.10/")?.absoluteString, "http://10.10.10.10")
        XCTAssertEqual(HDFormat.normalizeServerURL("https://nas.example.com:8443///")?.absoluteString, "https://nas.example.com:8443")
        XCTAssertEqual(HDFormat.normalizeServerURL("https://nas.example.com:8443/files?a=1#x")?.absoluteString, "https://nas.example.com:8443")
        XCTAssertNil(HDFormat.normalizeServerURL("   "))
        XCTAssertNil(HDFormat.normalizeServerURL("ftp://10.10.10.10"))
    }

    func testByteAndSpeedFormatters() {
        XCTAssertEqual(HDFormat.bytes(Int64(0)), "0 B")
        XCTAssertEqual(HDFormat.bytes(Int64(1536)), "1.50 KB")
        XCTAssertEqual(HDFormat.bytes(Int64(1024 * 1024 * 50)), "50.0 MB")
        XCTAssertEqual(HDFormat.speed(1024 * 1024 * 12.5), "12.5 MB/s")
        XCTAssertEqual(HDFormat.uptime(90061), "1天 1小时")
        XCTAssertEqual(HDFormat.runtimeMinutes(2520), "42 分钟")
    }

    func testDecodeMountWithIntOrStringID() throws {
        let json = """
        {
          "mounts": [
            {
              "id": 1,
              "name": "storage",
              "kind": "local",
              "path": "/srv/storage",
              "access": "rw",
              "disk": { "id": "dev-sda1", "total": 1800000000000, "used": 900000000000, "free": 900000000000 }
            },
            {
              "id": "2",
              "name": "115网盘",
              "kind": "115",
              "access": "ro"
            }
          ]
        }
        """.data(using: .utf8)!

        let decoded = try JSONDecoder().decode(MountsResponse.self, from: json)
        XCTAssertEqual(decoded.mounts?.count, 2)
        XCTAssertEqual(decoded.mounts?[0].id, "1")
        XCTAssertEqual(decoded.mounts?[0].isWritable, true)
        XCTAssertEqual(decoded.mounts?[0].disk?.usedRatio ?? 0, 0.5, accuracy: 0.001)
        XCTAssertEqual(decoded.mounts?[1].id, "2")
        XCTAssertEqual(decoded.mounts?[1].isWritable, false)
    }

    func testDecodeDockerStateAndOpenablePorts() throws {
        let json = """
        {
          "hostIp": "10.10.10.10",
          "info": { "connected": true, "cpu": 24.5, "totalMemory": 17179869184, "usedMemory": 6979321856 },
          "containers": [
            {
              "id": "abc123",
              "name": "immich-server",
              "image": "ghcr.io/immich-app/immich-server:release",
              "state": "running",
              "status": "Up 14 days",
              "cpu": 4.2,
              "memory": 1208.5,
              "portMappings": [
                { "hostPort": "2283", "containerPort": "2283", "protocol": "tcp", "localOnly": false },
                { "hostPort": "5432", "containerPort": "5432", "protocol": "tcp", "localOnly": true }
              ]
            }
          ]
        }
        """.data(using: .utf8)!

        let state = try JSONDecoder().decode(DockerStateResponse.self, from: json)
        XCTAssertEqual(state.hostIp, "10.10.10.10")
        let ctr = try XCTUnwrap(state.containers?.first)
        XCTAssertTrue(ctr.isRunning)
        XCTAssertEqual(ctr.openablePorts, ["2283"])
    }

    func testAPIURLBuilder() throws {
        let api = HarborDeskAPI(baseURL: URL(string: "http://10.10.10.10")!)
        let url = try api.makeURL(
            path: "/api/files",
            query: [URLQueryItem(name: "mountId", value: "1"), URLQueryItem(name: "path", value: "media/2026")]
        )
        XCTAssertEqual(url.absoluteString, "http://10.10.10.10/api/files?mountId=1&path=media/2026")
    }

    func testSessionTokenPreservedAndAttachedToRequests() throws {
        let json = #"{"user":{"id":1,"username":"admin","role":"admin"},"token":"tok-abc.sig-123"}"#.data(using: .utf8)!
        let loginRes = try JSONDecoder().decode(AuthLoginResponse.self, from: json)
        XCTAssertEqual(loginRes.token, "tok-abc.sig-123")

        let api = HarborDeskAPI(baseURL: URL(string: "http://10.10.10.10")!)
        api.restoreSessionCookie(try XCTUnwrap(loginRes.token))
        XCTAssertEqual(api.currentSessionCookieValue(), "tok-abc.sig-123")

        var req = URLRequest(url: URL(string: "http://10.10.10.10/api/mounts")!)
        api.applyAuthHeaders(to: &req)
        XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer tok-abc.sig-123")
        XCTAssertEqual(req.value(forHTTPHeaderField: "Cookie"), "harbordesk_session=tok-abc.sig-123")
    }

    func testChinesePathEncodingAndTextPreviewDecoding() throws {
        let api = HarborDeskAPI(baseURL: URL(string: "http://10.10.10.10")!)
        let url = try api.makeURL(
            path: "/api/files/raw",
            query: [
                URLQueryItem(name: "mountId", value: "1"),
                URLQueryItem(name: "path", value: "data/05.文档/华为工程师总结 linux笔记.pdf")
            ]
        )
        XCTAssertTrue(url.absoluteString.contains("mountId=1"))
        XCTAssertTrue(url.absoluteString.contains("path="))

        let json = #"{"content":"hello\n你好","size":12,"encoding":"gb18030","encodingLabel":"GB18030"}"#.data(using: .utf8)!
        let decoded = try JSONDecoder().decode(FileTextContentResponse.self, from: json)
        XCTAssertEqual(decoded.content, "hello\n你好")
        XCTAssertEqual(decoded.encodingLabel, "GB18030")
    }

    func testDecodeBackupTargetConfigAndUSBCopyModels() throws {
        let bkJson = """
        {
          "items": [
            {
              "id": "bk-1",
              "name": "照片快照",
              "kind": "restic",
              "target": "s3:https://r2.example.com/photos/nas",
              "targetConfig": {
                "type": "s3",
                "s3Provider": "Cloudflare",
                "s3Bucket": "photos",
                "s3Prefix": "nas"
              },
              "overdue": true,
              "verifyFailed": false,
              "lastSuccessAt": "2026-12-30T03:00:00Z"
            }
          ]
        }
        """.data(using: .utf8)!
        let bk = try JSONDecoder().decode(DataBackupJobsResponse.self, from: bkJson)
        let job = try XCTUnwrap(bk.items?.first)
        XCTAssertEqual(job.displayTarget, "Cloudflare · photos/nas")
        XCTAssertEqual(job.overdue, true)

        let usbJson = """
        {
          "status": { "rcloneReady": true, "taskCount": 1 },
          "tasks": [
            {
              "id": "u-1",
              "name": "相册镜像",
              "sourcePath": "/srv/storage/photos",
              "targetPath": "/mnt/hd-usb1/photos",
              "syncMode": "sync",
              "sourceReady": true,
              "targetReady": true
            }
          ],
          "history": []
        }
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(USBCopySnapshot.self, from: usbJson)
        let task = try XCTUnwrap(snap.tasks?.first)
        XCTAssertTrue(task.isMirrorSync)
        XCTAssertTrue(task.isReady)

        let api = HarborDeskAPI(baseURL: URL(string: "http://10.10.10.10")!)
        api.restoreSessionCookie("tok-stream")
        let req = try api.mediaStreamRequest(mountId: "1", relPath: "movies/demo.flv", kind: "video")
        XCTAssertTrue(req.url.absoluteString.contains("/api/files/video?"))
        XCTAssertEqual(req.headers["Authorization"], "Bearer tok-stream")
    }
}
