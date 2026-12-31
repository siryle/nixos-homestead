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
                                    text: disk.health ?? "正常",
                                    tone: (disk.health?.lowercased().contains("fail") == true) ? .danger : .success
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
                            HStack {
                                Text(job.name)
                                    .font(.subheadline.weight(.semibold))
                                Spacer()
                                HDStatusPill(
                                    text: job.running == true ? "运行中" : job.kind.uppercased(),
                                    tone: job.running == true ? .accent : .neutral
                                )
                            }
                            if let target = job.target {
                                Text(target)
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                                    .lineLimit(1)
                            }
                            HStack {
                                Text("计划：\(job.schedule ?? "手动")")
                                    .font(.caption2)
                                    .foregroundStyle(HDTheme.fgSecondary)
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
                                Text(rec.jobName ?? rec.kind ?? "备份")
                                    .font(.subheadline.weight(.medium))
                                Text(HDFormat.shortTimestamp(rec.startedAt))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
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
                            tone: reading.state == "online" ? .success : (reading.state == "on_battery" ? .warning : .neutral)
                        )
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

    private func stateLabel(_ state: String?) -> String {
        switch state {
        case "online": return "市电在线"
        case "on_battery": return "电池供电中"
        case "low_battery": return "电量告急"
        case "unreachable": return "通信中断"
        default: return "未启用"
        }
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
