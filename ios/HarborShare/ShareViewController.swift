import UIKit
import UniformTypeIdentifiers

// Stage private copies during the provider callback. Credentials never enter the extension.
final class ShareViewController: UIViewController {
    private var started = false
    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        guard !started else { return }
        started = true
        Task {
            do {
                guard let root = SharedNAS.inbox,
                      let items = extensionContext?.inputItems as? [NSExtensionItem] else { throw CocoaError(.fileNoSuchFile) }
                let files = items.flatMap { $0.attachments ?? [] }
                guard !files.isEmpty else { throw CocoaError(.fileNoSuchFile) }
                for file in files {
                    guard let type = file.registeredTypeIdentifiers.first(where: { UTType($0)?.conforms(to: .data) == true }) else { throw CocoaError(.fileReadUnsupportedScheme) }
                    try await Self.stage(file, type: type, root: root)
                }
                let alert = UIAlertController(title: "已加入待上传", message: "打开 HarborDesk，在文件空间选择目标目录后导入。", preferredStyle: .alert)
                alert.addAction(UIAlertAction(title: "完成", style: .default) { _ in
                    self.extensionContext?.completeRequest(returningItems: nil)
                })
                present(alert, animated: true)
            } catch { extensionContext?.cancelRequest(withError: error) }
        }
    }

    private static func stage(_ provider: NSItemProvider, type: String, root: URL) async throws {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            _ = provider.loadFileRepresentation(forTypeIdentifier: type) { url, error in
                do {
                    guard let url else { throw error ?? CocoaError(.fileNoSuchFile) }
                    let values = try url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey])
                    guard values.isRegularFile == true, values.isSymbolicLink != true else { throw CocoaError(.fileReadUnsupportedScheme) }
                    let dir = root.appendingPathComponent(UUID().uuidString)
                    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                    let tmp = dir.appendingPathComponent(".part")
                    try FileManager.default.copyItem(at: url, to: tmp)
                    try FileManager.default.setAttributes([.protectionKey: FileProtectionType.complete], ofItemAtPath: tmp.path)
                    try FileManager.default.moveItem(at: tmp, to: dir.appendingPathComponent(url.lastPathComponent))
                    c.resume()
                } catch { c.resume(throwing: error) }
            }
        }
    }
}
