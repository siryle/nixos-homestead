import SwiftUI

// MARK: - 1. Disks & SMART Detail View

struct DisksDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var overview: HostDiskOverview?
    @State private var error: String?

    var body: some View {
        List {
            if let disks = overview?.disks, !disks.isEmpty {
                Section("物理磁盘 (\(disks.count))") {
                    ForEach(disks) { disk in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text(disk.model?.isEmpty == false ? disk.model! : disk.name)
                                    .font(.subheadline.weight(.semibold))
                                Spacer()
                                HDStatusPill(
                                    text: diskHealthLabel(disk.health),
                                    tone: diskHealthTone(disk.health)
                                )
                            }
                            HStack(spacing: 12) {
                                Text(disk.path)
                                Text(HDFormat.bytes(disk.sizeBytes))
                                if let t = disk.tempC {
                                    Text("\(Int(t.rounded()))°C")
                                }
                                if let h = disk.powerOnHours {
                                    Text("\(h)h")
                                }
                            }
                            .font(.caption.monospaced())
                            .foregroundStyle(HDTheme.fgSecondary)
                        }
                        .padding(.vertical, 4)
                    }
                }
            } else if let error {
                Text(error).foregroundStyle(HDTheme.danger)
            } else if let overview {
                ContentUnavailableView(
                    "暂无物理磁盘",
                    systemImage: "internaldrive",
                    description: Text(overview.notice ?? "未检测到可用磁盘信息")
                )
            } else {
                ProgressView("正在读取磁盘信息…")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("磁盘管理")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            overview = try await appState.api.fetchDisksOverview()
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 2. Data Backup (Restic / Rclone) Detail View

struct BackupDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var status: DataBackupStatus?
    @State private var jobs: [DataBackupJob] = []
    @State private var history: [DataBackupRunRecord] = []
    @State private var error: String?

    var body: some View {
        List {
            if let status {
                Section("工具链状态") {
                    LabeledContent("Restic", value: status.resticReady == true ? (status.resticVersion ?? "就绪") : "未安装")
                    LabeledContent("Rclone", value: status.rcloneReady == true ? (status.rcloneVersion ?? "就绪") : "未安装")
                    LabeledContent("备份任务", value: "\(status.enabledCount ?? 0) 启用 / \(status.jobCount ?? 0) 总计")
                }
            }

            Section("备份任务") {
                if jobs.isEmpty {
                    Text(error ?? "暂无已配置的备份任务")
                        .foregroundStyle(HDTheme.fgSecondary)
                } else {
                    ForEach(jobs) { job in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Text(job.name)
                                    .font(.subheadline.weight(.semibold))
                                Spacer()
                                if job.overdue == true {
                                    HDStatusPill(text: "超期", tone: .danger)
                                } else if job.verifyFailed == true {
                                    HDStatusPill(text: "校验失败", tone: .danger)
                                } else if let cred = job.credentialError, !cred.isEmpty {
                                    HDStatusPill(text: "凭据异常", tone: .warning)
                                }
                                HDStatusPill(
                                    text: job.running == true ? "运行中" : job.kind.uppercased(),
                                    tone: job.running == true ? .accent : .neutral
                                )
                            }
                            Text(job.displayTarget)
                                .font(.caption2.monospaced())
                                .foregroundStyle(HDTheme.fgTertiary)
                                .lineLimit(2)
                            if let summary = job.lastSummary, !summary.isEmpty {
                                Text(summary)
                                    .font(.caption2)
                                    .foregroundStyle(HDTheme.fgSecondary)
                                    .lineLimit(2)
                            }
                            if let lastErr = job.lastError, !lastErr.isEmpty {
                                Text(lastErr)
                                    .font(.caption2)
                                    .foregroundStyle(HDTheme.danger)
                                    .lineLimit(2)
                            }
                            if let verifiedAt = job.verifiedAt, !verifiedAt.isEmpty {
                                Text("验证：\(HDFormat.shortTimestamp(verifiedAt)) \(job.verifyReport ?? "")")
                                    .font(.caption2)
                                    .foregroundStyle(job.verifyFailed == true ? HDTheme.danger : HDTheme.fgTertiary)
                                    .lineLimit(2)
                            }
                            HStack {
                                Text("计划：\(job.schedule ?? "手动")\(job.lastSuccessAt.map { " · 成功 \(HDFormat.shortTimestamp($0))" } ?? "")")
                                    .font(.caption2)
                                    .foregroundStyle(HDTheme.fgSecondary)
                                    .lineLimit(1)
                                Spacer()
                                if job.kind == "restic" {
                                    Button("验证") {
                                        Task {
                                            do {
                                                try await appState.api.verifyDataBackupJob(id: job.id, sample: true)
                                                appState.showToast("已提交验证任务「\(job.name)」")
                                                await load()
                                            } catch {
                                                appState.showToast(error.localizedDescription, isError: true)
                                            }
                                        }
                                    }
                                    .buttonStyle(.borderless)
                                    .font(.caption.weight(.medium))
                                    .disabled(job.running == true)
                                }
                                Button("立即运行") {
                                    Task {
                                        do {
                                            try await appState.api.runDataBackupJob(id: job.id)
                                            appState.showToast("已触发备份任务「\(job.name)」")
                                            await load()
                                        } catch {
                                            appState.showToast(error.localizedDescription, isError: true)
                                        }
                                    }
                                }
                                .buttonStyle(.borderless)
                                .font(.caption.weight(.semibold))
                                .disabled(job.running == true)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }
            }

            if !history.isEmpty {
                Section("最近执行记录") {
                    ForEach(history.prefix(10)) { rec in
                        let isOk = rec.status == "ok" || rec.status == "success"
                        let isCanceled = rec.status == "canceled"
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(rec.jobName ?? rec.kind ?? "备份")
                                        .font(.subheadline.weight(.medium))
                                    if rec.dryRun == true {
                                        HDStatusPill(text: "演练", tone: .neutral)
                                    }
                                }
                                Text(HDFormat.shortTimestamp(rec.startedAt))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                                if let err = rec.error, !err.isEmpty {
                                    Text(err)
                                        .font(.caption2)
                                        .foregroundStyle(HDTheme.danger)
                                        .lineLimit(2)
                                } else if let sum = rec.summary, !sum.isEmpty {
                                    Text(sum)
                                        .font(.caption2)
                                        .foregroundStyle(HDTheme.fgSecondary)
                                        .lineLimit(1)
                                }
                            }
                            Spacer()
                            HDStatusPill(
                                text: isOk ? "成功" : (isCanceled ? "已取消" : (rec.status ?? "失败")),
                                tone: isOk ? .success : (isCanceled ? .neutral : .danger)
                            )
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("数据备份")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            async let s = appState.api.fetchDataBackupStatus()
            async let j = appState.api.fetchDataBackupJobs()
            async let h = appState.api.fetchDataBackupHistory()
            status = try await s
            jobs = try await j
            history = try await h
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 2b. USB Copy & External Media Detail View

struct USBCopyDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var snapshot: USBCopySnapshot?
    @State private var volumes: [MediaVolume] = []
    @State private var error: String?
    @State private var confirmSyncTask: USBCopyTask?
    @State private var ejectVolume: MediaVolume?

    var body: some View {
        List {
            Section("外接 USB 存储 (\(volumes.count))") {
                if volumes.isEmpty {
                    Text("当前未检测到已接入的外接 USB 设备")
                        .foregroundStyle(HDTheme.fgSecondary)
                } else {
                    ForEach(volumes) { vol in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text(vol.displayName)
                                    .font(.subheadline.weight(.semibold))
                                Spacer()
                                HDStatusPill(
                                    text: vol.mounted == true ? (vol.writable == true ? "已挂载 · 读写" : "已挂载 · 只读") : "未挂载",
                                    tone: vol.mounted == true ? (vol.writable == true ? .success : .warning) : .neutral
                                )
                            }
                            HStack(spacing: 10) {
                                if let fs = vol.fs, !fs.isEmpty { Text(fs.uppercased()) }
                                if let sz = vol.size, sz > 0 { Text(HDFormat.bytes(sz)) }
                                if let mp = vol.mountPoint, !mp.isEmpty { Text(mp) }
                            }
                            .font(.caption2.monospaced())
                            .foregroundStyle(HDTheme.fgTertiary)
                            if let warn = vol.warning ?? vol.reason, !warn.isEmpty {
                                Text(warn)
                                    .font(.caption2)
                                    .foregroundStyle(HDTheme.warning)
                            }
                            if vol.mounted == true && (vol.reason ?? "").isEmpty {
                                HStack {
                                    Spacer()
                                    Button("安全弹出", role: .destructive) {
                                        ejectVolume = vol
                                    }
                                    .buttonStyle(.borderless)
                                    .font(.caption.weight(.semibold))
                                }
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }
            }

            Section("拷贝任务 (\(snapshot?.tasks?.count ?? 0))") {
                if let tasks = snapshot?.tasks, !tasks.isEmpty {
                    ForEach(tasks) { task in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text(task.name)
                                    .font(.subheadline.weight(.semibold))
                                Spacer()
                                HDStatusPill(
                                    text: task.running == true ? "运行中" : (task.isMirrorSync ? "镜像同步" : "单向更新"),
                                    tone: task.running == true ? .accent : (task.isMirrorSync ? .warning : .neutral)
                                )
                            }
                            Text("\(task.sourcePath) → \(task.targetPath)")
                                .font(.caption2.monospaced())
                                .foregroundStyle(HDTheme.fgTertiary)
                                .lineLimit(2)
                            if let err = task.lastError, !err.isEmpty {
                                Text(err).font(.caption2).foregroundStyle(HDTheme.danger).lineLimit(2)
                            } else if let sum = task.lastSummary, !sum.isEmpty {
                                Text(sum).font(.caption2).foregroundStyle(HDTheme.fgSecondary).lineLimit(2)
                            }
                            HStack {
                                Text(task.isReady ? "路径就绪" : "等待挂载")
                                    .font(.caption2)
                                    .foregroundStyle(task.isReady ? HDTheme.success : HDTheme.warning)
                                Spacer()
                                Button("演练") {
                                    Task { await runTask(task, dryRun: true) }
                                }
                                .buttonStyle(.borderless)
                                .font(.caption.weight(.medium))
                                .disabled(task.running == true || !task.isReady)

                                Button("立即同步") {
                                    if task.isMirrorSync {
                                        confirmSyncTask = task
                                    } else {
                                        Task { await runTask(task, dryRun: false) }
                                    }
                                }
                                .buttonStyle(.borderless)
                                .font(.caption.weight(.semibold))
                                .disabled(task.running == true || !task.isReady)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                } else {
                    Text(error ?? "暂无 USB 拷贝任务，可在 Web 工作台创建")
                        .foregroundStyle(HDTheme.fgSecondary)
                }
            }

            if let hist = snapshot?.history, !hist.isEmpty {
                Section("最近记录") {
                    ForEach(hist.prefix(10)) { rec in
                        let isOk = rec.status == "ok" || rec.status == "success"
                        let isCanceled = rec.status == "canceled"
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(rec.taskName ?? "USB 拷贝")
                                        .font(.subheadline.weight(.medium))
                                    if rec.dryRun == true {
                                        HDStatusPill(text: "演练", tone: .neutral)
                                    }
                                }
                                Text(HDFormat.shortTimestamp(rec.startedAt))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                            }
                            Spacer()
                            HDStatusPill(
                                text: isOk ? "成功" : (isCanceled ? "已取消" : "失败"),
                                tone: isOk ? .success : (isCanceled ? .neutral : .danger)
                            )
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("USB 拷贝")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
        .alert("确认执行镜像同步", isPresented: Binding(get: { confirmSyncTask != nil }, set: { if !$0 { confirmSyncTask = nil } })) {
            Button("取消", role: .cancel) { confirmSyncTask = nil }
            Button("确认镜像同步", role: .destructive) {
                if let t = confirmSyncTask {
                    confirmSyncTask = nil
                    Task { await runTask(t, dryRun: false) }
                }
            }
        } message: {
            Text("镜像同步会删除目标目录「\(confirmSyncTask?.targetPath ?? "")」中源目录不存在的多余文件，请确认目标路径无误。")
        }
        .alert("确认安全弹出设备", isPresented: Binding(get: { ejectVolume != nil }, set: { if !$0 { ejectVolume = nil } })) {
            Button("取消", role: .cancel) { ejectVolume = nil }
            Button("安全弹出", role: .destructive) {
                if let v = ejectVolume {
                    ejectVolume = nil
                    Task { await safeEject(v) }
                }
            }
        } message: {
            Text("将刷盘并卸载「\(ejectVolume?.displayName ?? "")」（\(ejectVolume?.mountPoint ?? "")）。")
        }
    }

    private func load() async {
        do {
            async let snap = appState.api.fetchUSBCopySnapshot()
            async let vols = appState.api.fetchMediaVolumes()
            snapshot = try await snap
            volumes = ((try? await vols) ?? []).filter { $0.external == true && $0.offline != true }
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func runTask(_ task: USBCopyTask, dryRun: Bool) async {
        do {
            try await appState.api.runUSBCopyTask(id: task.id, dryRun: dryRun)
            appState.showToast(dryRun ? "已启动演练「\(task.name)」" : "已启动同步「\(task.name)」")
            await load()
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func safeEject(_ vol: MediaVolume) async {
        do {
            try await appState.api.ejectMediaVolume(id: vol.id, instance: vol.instance)
            appState.showToast("已安全弹出「\(vol.displayName)」")
            await load()
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }
}

// MARK: - 3. UPS Protection Detail View

struct UPSDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var ups: UPSStatusView?
    @State private var error: String?

    var body: some View {
        List {
            if let reading = ups?.reading {
                Section("实时电源状态") {
                    LabeledContent("状态") {
                        HDStatusPill(
                            text: stateLabel(reading.state),
                            tone: stateTone(reading.state)
                        )
                    }
                    if let err = reading.error, !err.isEmpty {
                        LabeledContent("异常信息", value: err)
                            .foregroundStyle(HDTheme.danger)
                    }
                    if ups?.autoShutdownArmed == true, let sec = ups?.shutdownCountdownSec, sec > 0 {
                        LabeledContent("自动关机倒计时", value: "\(sec) 秒")
                            .foregroundStyle(HDTheme.danger)
                    }
                    LabeledContent("电池电量", value: reading.batteryCharge.map { "\(Int($0.rounded()))%" } ?? "—")
                    LabeledContent("预计续航", value: HDFormat.runtimeMinutes(reading.batteryRuntimeSec))
                    LabeledContent("当前负载", value: reading.loadPct.map { "\(Int($0.rounded()))%" } ?? "—")
                    if let vin = reading.inputVoltage {
                        LabeledContent("输入电压", value: String(format: "%.1f V", vin))
                    }
                    if let model = reading.model, !model.isEmpty {
                        LabeledContent("设备型号", value: model)
                    }
                }

                if let settings = ups?.settings {
                    Section("保护策略") {
                        LabeledContent("自动安全关机", value: settings.autoShutdown == true ? "已开启" : "未开启")
                        LabeledContent("低电量告警阈值", value: "\(settings.lowBatteryPct ?? 25)%")
                        LabeledContent("强制关机阈值", value: "\(settings.criticalBatteryPct ?? 15)%")
                    }
                }
            } else if let error {
                Text(error).foregroundStyle(HDTheme.danger)
            } else {
                ProgressView("正在读取 NUT UPS 状态…")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("UPS 保护")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func stateTone(_ state: String?) -> HDPillTone {
        switch state {
        case "online": return .success
        case "on_battery": return .warning
        case "low_battery", "unreachable": return .danger
        default: return .neutral
        }
    }

    private func stateLabel(_ state: String?) -> String {
        switch state {
        case "online": return "市电在线"
        case "on_battery": return "电池供电中"
        case "low_battery": return "电量告急"
        case "unreachable": return "通信中断"
        default: return "未启用"
        }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            ups = try await appState.api.fetchUPSStatus()
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 4. Network Detail View

struct NetworkDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var overview: HostNetOverview?
    @State private var error: String?

    var body: some View {
        List {
            if let overview {
                Section("路由与 DNS") {
                    LabeledContent("默认网关", value: overview.defaultGateway ?? "—")
                    LabeledContent("DNS", value: (overview.dnsServers ?? []).joined(separator: ", "))
                }
                Section("网络接口") {
                    ForEach(overview.interfaces ?? []) { iface in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(iface.name)
                                    .font(.subheadline.monospaced().weight(.semibold))
                                if iface.defaultRoute == true {
                                    HDStatusPill(text: "默认路由", tone: .accent)
                                }
                                Spacer()
                                HDStatusPill(
                                    text: iface.state ?? "unknown",
                                    tone: iface.state?.lowercased() == "up" ? .success : .neutral
                                )
                            }
                            if let ips = iface.ipv4, !ips.isEmpty {
                                Text(ips.joined(separator: " · "))
                                    .font(.caption.monospaced())
                                    .foregroundStyle(HDTheme.fgSecondary)
                            }
                            if let speed = iface.speedMbps, speed > 0 {
                                Text("速率 \(speed) Mbps · \(iface.mac ?? "")")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                            }
                        }
                        .padding(.vertical, 3)
                    }
                }
            } else if let error {
                Text(error).foregroundStyle(HDTheme.danger)
            } else {
                ProgressView("正在读取网络配置…")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("网络管理")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            overview = try await appState.api.fetchNetworkOverview()
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 5. SMB Detail View

struct SMBDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var smb: HostSMBStatus?
    @State private var error: String?

    var body: some View {
        List {
            if let smb {
                Section("服务状态") {
                    LabeledContent("Samba 服务") {
                        HDStatusPill(
                            text: smb.serviceActive == true ? "运行中" : "已停止",
                            tone: smb.serviceActive == true ? .success : .danger
                        )
                    }
                    if let addr = smb.hostAddress, !addr.isEmpty {
                        LabeledContent("访问地址", value: "smb://\(addr)")
                    }
                }
                Section("共享目录 (\(smb.config?.shares?.count ?? 0))") {
                    ForEach(smb.config?.shares ?? []) { share in
                        VStack(alignment: .leading, spacing: 3) {
                            HStack {
                                Text(share.name).font(.subheadline.weight(.semibold))
                                Spacer()
                                HDStatusPill(
                                    text: share.readOnly == true ? "只读" : "读写",
                                    tone: share.readOnly == true ? .neutral : .accent
                                )
                            }
                            Text(share.path)
                                .font(.caption2.monospaced())
                                .foregroundStyle(HDTheme.fgTertiary)
                        }
                    }
                }
                if let sessions = smb.sessions, !sessions.isEmpty {
                    Section("活跃连接 (\(sessions.count))") {
                        ForEach(sessions) { s in
                            LabeledContent("\(s.username) @ \(s.machine)", value: s.share ?? s.protocolVersion ?? "SMB3")
                        }
                    }
                }
            } else if let error {
                Text(error).foregroundStyle(HDTheme.danger)
            } else {
                ProgressView("正在读取 SMB 共享…")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("文件共享 (SMB3)")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            smb = try await appState.api.fetchSMBStatus()
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 6. NixOS System & Generations Detail View

struct SystemUpdateDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var sys: HostSystemOverview?
    @State private var error: String?

    var body: some View {
        List {
            if let sys {
                Section("当前主机") {
                    LabeledContent("主机名", value: sys.hostname ?? "—")
                    LabeledContent("NixOS 版本", value: sys.nixosVersion ?? "—")
                    LabeledContent("内核版本", value: sys.kernelVersion ?? "—")
                    LabeledContent("当前世代", value: sys.activeGen.map { "#\($0)" } ?? "—")
                    LabeledContent("连续运行", value: HDFormat.uptime(sys.uptimeSec))
                    if let free = sys.rootFreeBytes, let total = sys.rootTotalBytes, total > 0 {
                        LabeledContent("系统盘剩余", value: "\(HDFormat.bytes(free)) / \(HDFormat.bytes(total))")
                    }
                }

                if let gens = sys.generations, !gens.isEmpty {
                    Section("系统世代列表 (\(gens.count))") {
                        ForEach(gens.prefix(12)) { gen in
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("世代 #\(gen.number)")
                                        .font(.subheadline.monospaced().weight(.semibold))
                                    Text("\(gen.nixosVersion ?? "") · \(gen.date ?? "")")
                                        .font(.caption2.monospaced())
                                        .foregroundStyle(HDTheme.fgTertiary)
                                }
                                Spacer()
                                if gen.current == true {
                                    HDStatusPill(text: "当前运行", tone: .success)
                                }
                            }
                        }
                    }
                }
            } else if let error {
                Text(error).foregroundStyle(HDTheme.danger)
            } else {
                ProgressView("正在读取 NixOS 状态…")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("NixOS 系统与世代")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            sys = try await appState.api.fetchSystemOverview()
            appState.systemOverview = sys
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 7. Logs Detail View

struct LogsDetailView: View {
    @Environment(AppState.self) private var appState
    @State private var entries: [LogEntry] = []
    @State private var levelFilter: String = ""
    @State private var error: String?

    var body: some View {
        List {
            Section {
                Picker("级别", selection: $levelFilter) {
                    Text("全部").tag("")
                    Text("ERROR").tag("ERROR")
                    Text("WARN").tag("WARN")
                    Text("INFO").tag("INFO")
                }
                .pickerStyle(.segmented)
            }

            Section("最近日志 (\(entries.count))") {
                if let error {
                    Text(error).foregroundStyle(HDTheme.danger)
                } else if entries.isEmpty {
                    Text("暂无匹配日志").foregroundStyle(HDTheme.fgSecondary)
                } else {
                    ForEach(entries) { entry in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                HDStatusPill(
                                    text: entry.level ?? "INFO",
                                    tone: toneFor(entry.level)
                                )
                                Text(entry.component_label ?? entry.component ?? "")
                                    .font(.caption.weight(.medium))
                                    .foregroundStyle(HDTheme.fgSecondary)
                                Spacer()
                                Text(HDFormat.shortTimestamp(entry.timestamp))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                            }
                            Text(entry.message ?? "")
                                .font(.footnote)
                                .foregroundStyle(HDTheme.fg)
                        }
                        .padding(.vertical, 3)
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("运行日志")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: levelFilter) { await load() }
        .refreshable { await load() }
    }

    private func toneFor(_ level: String?) -> HDPillTone {
        switch level {
        case "ERROR": return .danger
        case "WARN": return .warning
        case "SUCCESS": return .success
        default: return .accent
        }
    }

    private func diskHealthLabel(_ health: String?) -> String {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return "未知" }
        if upper.contains("FAIL") { return "异常" }
        if upper == "PASSED" || upper == "OK" { return "正常" }
        return health ?? "未知"
    }

    private func diskHealthTone(_ health: String?) -> HDPillTone {
        let upper = (health ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if upper.isEmpty || upper == "UNKNOWN" { return .neutral }
        if upper.contains("FAIL") { return .danger }
        if upper == "PASSED" || upper == "OK" { return .success }
        return .warning
    }

    private func load() async {
        do {
            entries = try await appState.api.fetchLogs(level: levelFilter)
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - 8. Power Control Sheet

struct PowerControlSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss

    @State private var powerState: HostSystemPowerState?
    @State private var powerSyncedAt: Date = .now
    @State private var pendingAction: String?
    @State private var showRestartWorkbenchAlert: Bool = false
    @State private var confirmInput: String = ""
    @State private var isBusy: Bool = false

    var body: some View {
        NavigationStack {
            List {
                if powerState?.pending == true {
                    Section {
                        HStack {
                            TimelineView(.periodic(from: .now, by: 1)) { tick in
                                let base = powerState?.remainingSec ?? 0
                                let elapsed = max(0, Int(tick.date.timeIntervalSince(powerSyncedAt)))
                                let seconds = max(0, base - elapsed)
                                if powerState?.action == "poweroff" || powerState?.action == "reboot" {
                                    Text("服务器即将\(powerState?.action == "poweroff" ? "关机" : "重启")（剩余 \(seconds)s）")
                                } else {
                                    Text("检测到电源计划，操作类型和执行时间未知")
                                }
                            }
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(HDTheme.warning)
                            Spacer()
                            Button("取消") {
                                Task { await submitPower("cancel", confirm: nil) }
                            }
                            .buttonStyle(.borderedProminent)
                        }
                    }
                }

                Section("工作台") {
                    Button {
                        showRestartWorkbenchAlert = true
                    } label: {
                        Label("重启 HarborDesk 工作台（不影响容器）", systemImage: "arrow.triangle.2.circlepath")
                    }
                    .disabled(isBusy)
                }

                Section("宿主机电源") {
                    Button {
                        confirmInput = ""
                        pendingAction = "reboot"
                    } label: {
                        Label("重启服务器", systemImage: "arrow.clockwise")
                            .foregroundStyle(HDTheme.warning)
                    }
                    .disabled(isBusy)

                    Button(role: .destructive) {
                        confirmInput = ""
                        pendingAction = "poweroff"
                    } label: {
                        Label("安全关闭服务器", systemImage: "power")
                    }
                    .disabled(isBusy)
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("主机电源控制")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .alert(
                pendingAction == "poweroff" ? "确认关闭服务器" : "确认重启服务器",
                isPresented: Binding(get: { pendingAction != nil }, set: { if !$0 { pendingAction = nil } })
            ) {
                let requiredWord = pendingAction == "poweroff" ? "POWEROFF" : "REBOOT"
                TextField("请输入 \(requiredWord) 确认", text: $confirmInput)
                    .textInputAutocapitalization(.characters)
                Button("取消", role: .cancel) { pendingAction = nil }
                Button("确认执行", role: .destructive) {
                    if let act = pendingAction {
                        let word = confirmInput.trimmingCharacters(in: .whitespacesAndNewlines)
                        pendingAction = nil
                        Task { await submitPower(act, confirm: word) }
                    }
                }
            } message: {
                Text("确认后将在 5 秒倒计时结束时执行，期间可随时取消。")
            }
            .alert("确认重启工作台", isPresented: $showRestartWorkbenchAlert) {
                Button("取消", role: .cancel) {}
                Button("重启工作台", role: .destructive) {
                    Task {
                        isBusy = true
                        defer { isBusy = false }
                        do {
                            try await appState.api.restartWorkbench()
                            appState.showToast("已请求重启 HarborDesk 工作台")
                            dismiss()
                        } catch {
                            appState.showToast(error.localizedDescription, isError: true)
                        }
                    }
                }
            } message: {
                Text("将重新加载 HarborDesk 服务，运行中的 Docker 容器不受影响。")
            }
            .task {
                let overview = try? await appState.api.fetchSystemOverview()
                if !isBusy && powerState == nil {
                    powerState = overview?.power
                    powerSyncedAt = .now
                }
            }
        }
    }

    private func submitPower(_ action: String, confirm: String?) async {
        isBusy = true
        defer { isBusy = false }
        do {
            powerState = try await appState.api.sendSystemPower(action: action, confirm: confirm)
            powerSyncedAt = .now
            appState.showToast(action == "cancel" ? "已取消电源操作" : "已提交主机电源指令")
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }
}
