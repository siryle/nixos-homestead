import Foundation

enum HDFormat {
    static func bytes(_ value: Double?, zero: String = "0 B") -> String {
        guard let value, value.isFinite, value > 0 else { return zero }
        let units = ["B", "KB", "MB", "GB", "TB", "PB"]
        var v = value
        var idx = 0
        while v >= 1024 && idx < units.count - 1 {
            v /= 1024
            idx += 1
        }
        if idx == 0 {
            return "\(Int(v)) B"
        }
        let digits = v >= 100 ? 0 : (v >= 10 ? 1 : 2)
        return String(format: "%.\(digits)f %@", v, units[idx])
    }

    static func bytes(_ value: Int64?, zero: String = "0 B") -> String {
        guard let value else { return zero }
        return bytes(Double(value), zero: zero)
    }

    static func speed(_ bytesPerSec: Double?) -> String {
        guard let bytesPerSec, bytesPerSec.isFinite, bytesPerSec > 0 else { return "0 B/s" }
        return "\(bytes(bytesPerSec))/s"
    }

    static func memoryMB(_ mb: Double?) -> String {
        guard let mb, mb.isFinite, mb > 0 else { return "—" }
        return bytes(mb * 1024 * 1024, zero: "—")
    }

    static func uptime(_ seconds: Int?) -> String {
        guard let seconds, seconds > 0 else { return "—" }
        let days = seconds / 86400
        let hours = (seconds % 86400) / 3600
        let mins = (seconds % 3600) / 60
        if days > 0 { return "\(days)天 \(hours)小时" }
        if hours > 0 { return "\(hours)小时 \(mins)分" }
        return "\(max(1, mins))分钟"
    }

    static func runtimeMinutes(_ seconds: Double?) -> String {
        guard let seconds, seconds.isFinite, seconds >= 0 else { return "—" }
        let mins = Int((seconds / 60).rounded())
        if mins < 60 { return "\(mins) 分钟" }
        let h = mins / 60
        let m = mins % 60
        return "\(h) 小时 \(m) 分"
    }

    private static let formatterLock = NSLock()
    private nonisolated(unsafe) static let isoFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    private nonisolated(unsafe) static let isoStandard: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()
    private static let todayFormatter: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "zh_CN")
        f.dateFormat = "HH:mm"
        return f
    }()
    private static let dateTimeFormatter: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "zh_CN")
        f.dateFormat = "MM-dd HH:mm"
        return f
    }()

    static func shortTimestamp(_ raw: String?) -> String {
        guard let raw, !raw.isEmpty else { return "—" }
        return formatterLock.withLock {
            let parsed = isoFractional.date(from: raw) ?? isoStandard.date(from: raw)
            guard let date = parsed else {
                return String(raw.prefix(16)).replacingOccurrences(of: "T", with: " ")
            }
            return Calendar.current.isDateInToday(date)
                ? todayFormatter.string(from: date)
                : dateTimeFormatter.string(from: date)
        }
    }

    static func normalizeServerURL(_ raw: String) -> URL? {
        var trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if !trimmed.contains("://") {
            trimmed = "http://\(trimmed)"
        }
        guard var comps = URLComponents(string: trimmed),
              let scheme = comps.scheme?.lowercased(),
              (scheme == "http" || scheme == "https"),
              let host = comps.host,
              !host.isEmpty else {
            return nil
        }
        comps.scheme = scheme
        comps.path = ""
        comps.query = nil
        comps.fragment = nil
        return comps.url
    }
}
