import SwiftUI
import ActivityKit
import WidgetKit

struct Status: TimelineEntry {
    let date = Date()
    var summary: String
}
struct StatusProvider: TimelineProvider {
    func placeholder(in context: Context) -> Status { Status(summary: "NAS 状态") }
    func getSnapshot(in context: Context, completion: @escaping (Status) -> Void) {
        completion(Status(summary: UserDefaults(suiteName: SharedNAS.group)?.string(forKey: "summary") ?? "请打开 HarborDesk"))
    }
    func getTimeline(in context: Context, completion: @escaping (Timeline<Status>) -> Void) {
        getSnapshot(in: context) { completion(Timeline(entries: [$0], policy: .never)) }
    }
}
@main struct HarborWidgets: WidgetBundle {
    var body: some Widget {
        NASStatusWidget()
        TransferWidget()
    }
}
struct NASStatusWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "NASStatus", provider: StatusProvider()) { entry in
            VStack(alignment: .leading, spacing: 8) {
                Label("HarborDesk", systemImage: "externaldrive.connected.to.line.below").bold()
                Text(entry.summary).font(.caption)
            }.containerBackground(.fill.tertiary, for: .widget)
        }.configurationDisplayName("NAS 状态").description("显示最近一次同步的状态与任务数。")
    }
}
struct TransferWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: UploadAttributes.self) { context in
            ProgressView("上传 \(context.attributes.count) 项 · \(context.state.percent)%", value: Double(context.state.percent), total: 100).padding()
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.center) {
                    ProgressView("上传 \(context.state.percent)%", value: Double(context.state.percent), total: 100)
                }
            } compactLeading: {
                Image(systemName: "arrow.up.circle")
            } compactTrailing: {
                Text("\(context.state.percent)%")
            } minimal: {
                Image(systemName: "arrow.up")
            }
        }
    }
}
