import Foundation
import ActivityKit

enum SharedNAS {
    static let group = "group.com.homestead.harbordesk"
    static var inbox: URL? {
        FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group)?
            .appendingPathComponent("Incoming", isDirectory: true)
    }
}

struct UploadAttributes: ActivityAttributes {
    struct ContentState: Codable, Hashable { var percent: Int }
    let count: Int
}
