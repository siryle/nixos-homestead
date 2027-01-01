import SwiftUI
import UserNotifications
import QuickLook

struct MobilePanel: View {
    @Environment(AppState.self) private var app
    @Environment(\.dismiss) private var dismiss
    @AppStorage("hd.lock") private var lock = false
    @State private var files = MobileTools.inbox()
    @State private var pins: [MobileTools.Pin] = []
    @State private var preview: URL?
    @State private var fallback = ""
    @State private var message = ""
    let canUpload: Bool
    let destination: String
    let upload: ([URL]) -> Void

    var body: some View {
        NavigationStack {
            List {
                Section("分享收件箱") {
                    ForEach(files, id: \.self) { url in
                        Button(url.lastPathComponent) { preview = url }
                            .swipeActions {
                                Button("丢弃", role: .destructive) {
                                    do {
                                        try FileManager.default.removeItem(at: url)
                                        files = MobileTools.inbox()
                                    } catch { message = error.localizedDescription }
                                }
                            }
                    }
                    Button("上传 \(files.count) 项至 \(destination)") { upload(files) }
                        .disabled(!canUpload || files.isEmpty)
                }
                Section {
                    ForEach(pins) { pin in
                        Button(pin.name) { preview = pin.url }
                            .swipeActions {
                                Button("删除本地副本", role: .destructive) {
                                    do {
                                        try MobileTools.remove(pin, profile: app.activeProfile)
                                        pins = MobileTools.pins(app.activeProfile)
                                    } catch { message = error.localizedDescription }
                                }
                            }
                    }
                    Button("立即同步") { Task { await MobileTools.sync(app) } }
                } header: { Text("离线收藏") } footer: {
                    Text("回到前台时更新未修改的副本。系统“文件”中的副本可独立访问，不受应用锁保护。")
                }
                Section("访问与通知") {
                    Button(lock ? "关闭生物识别锁" : "启用生物识别锁") {
                        Task {
                            if await BiometricAuth.authenticate(reason: "修改应用锁") { lock.toggle() }
                            else { message = "未通过生物识别" }
                        }
                    }
                    Picker("连接失败时切换", selection: $fallback) {
                        Text("不切换").tag("")
                        ForEach(app.profiles.filter { $0.id != app.activeProfile.id }) { p in
                            Text(p.displayHost).tag(p.id)
                        }
                    }.onChange(of: fallback) { _, id in
                        UserDefaults.standard.set(id, forKey: "fallback." + app.activeProfile.id)
                    }
                    Button("绑定本机接收 NAS 系统通知") {
                        Task {
                            do {
                                guard try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) else { message = "请在系统设置中启用通知"; return }
                                UserDefaults.standard.set(app.activeProfile.id, forKey: "push.profile")
                                UIApplication.shared.registerForRemoteNotifications()
                            } catch { message = error.localizedDescription }
                        }
                    }
                }
                if !message.isEmpty { Text(message).foregroundStyle(.secondary) }
            }
            .navigationTitle("移动端与离线收藏")
            .toolbar { Button("完成") { dismiss() } }
            .onAppear {
                pins = MobileTools.pins(app.activeProfile)
                fallback = UserDefaults.standard.string(forKey: "fallback." + app.activeProfile.id) ?? ""
            }
            .quickLookPreview($preview)
        }
    }
}
