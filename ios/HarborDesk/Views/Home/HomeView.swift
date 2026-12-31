import SwiftUI

struct HomeView: View {
    @Environment(AppState.self) private var appState

    @State private var showSearch = false
    @State private var showTasks = false

    private var cpuPct: Double {
        max(0, min(100, appState.dockerState?.info?.cpu ?? 0))
    }

    private var memUsed: Int64 {
        appState.dockerState?.info?.usedMemory ?? 0
    }

    private var memTotal: Int64 {
        appState.dockerState?.info?.totalMemory ?? 0
    }

    private var memPct: Double {
        guard memTotal > 0 else { return 0 }
        return max(0, min(100, Double(memUsed) / Double(memTotal) * 100))
    }

    private var runningContainersCount: Int {
        (appState.dockerState?.containers ?? []).filter(\.isRunning).count
    }

    private var totalContainersCount: Int {
        (appState.dockerState?.containers ?? []).count
    }

    var body: some View {
        NavigationStack {
            ZStack {
                HDPageBackground()

                ScrollView {
                    VStack(spacing: 12) {
                        headerBar

                        // Active Background Task Banner (SSE)
                        if let primary = appState.activeTasks.first {
                            activeTaskBanner(primary)
                        }

                        // Bento Live Telemetry Cards
                        if appState.isAdmin {
                            bentoMetricsRow
                        }

                        // Storage Pools & Mounts Card
                        storagePoolsCard

                        // fnOS-style 4x2 Quick App Grid
                        quickAppsGrid

                        // Container Quick Overview (Admin)
                        if appState.isAdmin, totalContainersCount > 0 {
                            containerSummaryCard
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .padding(.bottom, 24)
                }
                .refreshable {
                    await appState.refreshDashboard()
                }
            }
            .toolbar(.hidden, for: .navigationBar)
            .sheet(isPresented: $showSearch) {
                GlobalSearchSheet()
                    .presentationDetents([.large])
                    .presentationDragIndicator(.visible)
            }
            .sheet(isPresented: $showTasks) {
                TasksSheet()
                    .presentationDetents([.medium, .large])
                    .presentationDragIndicator(.visible)
            }
        }
    }

    private var headerBar: some View {
        HStack(alignment: .center, spacing: 12) {
            VStack(alignment: .leading, spacing: 3) {
                Text(appState.status?.hostname ?? appState.activeProfile.name)
                    .font(.title2.weight(.bold))
                    .foregroundStyle(HDTheme.fg)
                    .lineLimit(1)

                HStack(spacing: 6) {
                    Circle()
                        .fill(appState.isReachable ? HDTheme.success : HDTheme.danger)
                        .frame(width: 7, height: 7)
                    Text(appState.isReachable ? appState.activeProfile.displayHost : "连接中断 · \(appState.activeProfile.displayHost)")
                        .font(.caption.monospaced())
                        .foregroundStyle(appState.isReachable ? HDTheme.fgSecondary : HDTheme.danger)
                    if let gen = appState.systemOverview?.activeGen, gen > 0 {
                        Text("·")
                            .foregroundStyle(HDTheme.fgTertiary)
                        Text("NixOS #\(gen)")
                            .font(.caption.monospaced())
                            .foregroundStyle(HDTheme.fgSecondary)
                    } else if let ver = appState.status?.version {
                        Text("·")
                            .foregroundStyle(HDTheme.fgTertiary)
                        Text("v\(ver)")
                            .font(.caption.monospaced())
                            .foregroundStyle(HDTheme.fgSecondary)
                    }
                }
            }

            Spacer()

            HStack(spacing: 8) {
                Button {
                    showSearch = true
                } label: {
                    Image(systemName: "magnifyingglass")
                        .font(.body.weight(.medium))
                        .foregroundStyle(HDTheme.fg)
                        .frame(width: 40, height: 40)
                        .background(HDTheme.card)
                        .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
                }
                .accessibilityLabel("全局搜索")

                Button {
                    showTasks = true
                } label: {
                    ZStack(alignment: .topTrailing) {
                        Image(systemName: "bell")
                            .font(.body.weight(.medium))
                            .foregroundStyle(HDTheme.fg)
                            .frame(width: 40, height: 40)
                            .background(HDTheme.card)
                            .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
                            .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).stroke(HDTheme.border, lineWidth: 1))

                        if !appState.activeTasks.isEmpty {
                            Circle()
                                .fill(HDTheme.danger)
                                .frame(width: 9, height: 9)
                                .offset(x: -7, y: 7)
                        }
                    }
                }
                .accessibilityLabel("任务与通知")
            }
        }
        .padding(.vertical, 4)
    }

    private func activeTaskBanner(_ task: WorkspaceTask) -> some View {
        Button {
            showTasks = true
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "arrow.triangle.2.circlepath.circle.fill")
                    .font(.title3)
                    .foregroundStyle(HDTheme.accent)
                VStack(alignment: .leading, spacing: 5) {
                    Text(appState.activeTasks.count > 1 ? "\(appState.activeTasks.count) 项后台任务运行中" : task.title)
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(HDTheme.fg)
                        .lineLimit(1)
                    HDProgressBar(
                        progress: (task.progress ?? 0) / 100.0,
                        colors: [HDTheme.accent, HDTheme.cyan],
                        height: 4
                    )
                }
                Text(task.progress.map { "\(Int($0.rounded()))%" } ?? "进行中")
                    .font(.caption.monospaced().weight(.bold))
                    .foregroundStyle(HDTheme.accent)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 11)
            .background(HDTheme.accent.opacity(0.11))
            .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 16, style: .continuous)
                    .stroke(HDTheme.accent.opacity(0.24), lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
    }

    private var bentoMetricsRow: some View {
        HStack(spacing: 10) {
            // CPU + Temp + Fan Card
            Button {
                appState.selectedTab = .monitor
            } label: {
                HDCard(padding: 13) {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            Text("CPU · 温度")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Spacer()
                            Text(appState.hardware?.cpuTempC.map { "\(Int($0.rounded()))°C" } ?? "—")
                                .font(.caption2.monospaced())
                                .foregroundStyle(HDTheme.fgTertiary)
                        }
                        HStack(spacing: 10) {
                            HDRingGauge(progress: cpuPct / 100.0, tint: HDTheme.accent, size: 42)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(alignment: .firstTextBaseline, spacing: 2) {
                                    Text("\(Int(cpuPct.rounded()))")
                                        .font(.title3.monospaced().weight(.bold))
                                        .foregroundStyle(HDTheme.fg)
                                    Text("%")
                                        .font(.caption2)
                                        .foregroundStyle(HDTheme.fgTertiary)
                                }
                                Text(appState.hardware?.fans?.first.map { "\($0.rpm) RPM" } ?? "\(appState.hardware?.cpuCores ?? appState.dockerState?.info?.cpus ?? 0) 核")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgSecondary)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 0)
                        }
                    }
                }
            }
            .buttonStyle(.plain)

            // Memory + UPS Card
            Button {
                appState.selectedTab = .monitor
            } label: {
                HDCard(padding: 13) {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            Text("内存 · UPS")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Spacer()
                            if let ups = appState.infra?.ups, ups.enabled == true {
                                let upsColor: Color = ups.state == "online"
                                    ? HDTheme.success
                                    : (ups.state == "low_battery" || ups.state == "unreachable" ? HDTheme.danger : HDTheme.warning)
                                Text(ups.state == "unreachable" ? "中断" : (ups.chargePct.map { "\(Int($0.rounded()))%" } ?? "在线"))
                                    .font(.caption2.monospaced().weight(.semibold))
                                    .foregroundStyle(upsColor)
                            } else {
                                Text(HDFormat.bytes(memTotal, zero: "—"))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                            }
                        }
                        HStack(spacing: 10) {
                            HDRingGauge(progress: memPct / 100.0, tint: HDTheme.purple, size: 42)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(alignment: .firstTextBaseline, spacing: 2) {
                                    Text("\(Int(memPct.rounded()))")
                                        .font(.title3.monospaced().weight(.bold))
                                        .foregroundStyle(HDTheme.fg)
                                    Text("%")
                                        .font(.caption2)
                                        .foregroundStyle(HDTheme.fgTertiary)
                                }
                                Text(memTotal > 0 ? "\(HDFormat.bytes(memUsed))/\(HDFormat.bytes(memTotal))" : "—")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgSecondary)
                                    .lineLimit(1)
                                    .minimumScaleFactor(0.8)
                            }
                            Spacer(minLength: 0)
                        }
                    }
                }
            }
            .buttonStyle(.plain)
        }
    }

    private var storagePoolsCard: some View {
        Button {
            appState.selectedTab = .files
        } label: {
            HDCard {
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text("存储空间与挂载")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(HDTheme.fg)
                        Spacer()
                        Text("\(appState.mounts.count) 个卷")
                            .font(.caption.monospaced())
                            .foregroundStyle(HDTheme.fgTertiary)
                    }

                    if appState.storagePools.isEmpty {
                        Text(appState.mounts.isEmpty ? "正在读取挂载卷…" : "已挂载 \(appState.mounts.count) 个远程或本地存储卷")
                            .font(.footnote)
                            .foregroundStyle(HDTheme.fgSecondary)
                    } else {
                        ForEach(Array(appState.storagePools.prefix(3).enumerated()), id: \.element.id) { idx, pool in
                            VStack(spacing: 5) {
                                HStack {
                                    HStack(spacing: 6) {
                                        Text(pool.name)
                                            .font(.footnote.weight(.semibold))
                                            .foregroundStyle(HDTheme.fg)
                                        Text(pool.kindLabel)
                                            .font(.system(size: 10, weight: .medium))
                                            .foregroundStyle(HDTheme.fgSecondary)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(HDTheme.surfaceSecondary)
                                            .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
                                    }
                                    Spacer()
                                    Text("\(HDFormat.bytes(pool.disk?.used)) / \(HDFormat.bytes(pool.disk?.total))")
                                        .font(.caption2.monospaced())
                                        .foregroundStyle(HDTheme.fgSecondary)
                                }
                                let ratio = pool.disk?.usedRatio ?? 0
                                let barColors: [Color] = ratio >= 0.9
                                    ? [HDTheme.danger, Color.orange]
                                    : (idx % 2 == 1 ? [HDTheme.success, Color.mint] : [HDTheme.accent, HDTheme.cyan])
                                HDProgressBar(progress: ratio, colors: barColors, height: 6)
                            }
                        }
                    }
                }
            }
        }
        .buttonStyle(.plain)
    }

    private struct QuickAppItem: Identifiable {
        let id: String
        let title: String
        let icon: String
        let top: Color
        let bot: Color
        let adminOnly: Bool
        let action: () -> Void
    }

    private var quickAppsGrid: some View {
        let allItems: [QuickAppItem] = [
            QuickAppItem(id: "files", title: "文件空间", icon: "folder.fill", top: Color(red: 0.376, green: 0.647, blue: 0.980), bot: Color(red: 0.114, green: 0.306, blue: 0.847), adminOnly: false) {
                appState.selectedTab = .files
            },
            QuickAppItem(id: "docker", title: "容器与栈", icon: "shippingbox.fill", top: Color(red: 0.220, green: 0.741, blue: 0.973), bot: Color(red: 0.059, green: 0.298, blue: 0.506), adminOnly: true) {
                appState.selectedTab = .docker
            },
            QuickAppItem(id: "monitor", title: "资源监控", icon: "waveform.path.ecg", top: Color(red: 0.220, green: 0.741, blue: 0.973), bot: Color(red: 0.067, green: 0.369, blue: 0.349), adminOnly: true) {
                appState.selectedTab = .monitor
            },
            QuickAppItem(id: "backup", title: "数据备份", icon: "externaldrive.badge.timemachine", top: Color(red: 0.204, green: 0.827, blue: 0.600), bot: Color(red: 0.016, green: 0.471, blue: 0.341), adminOnly: true) {
                appState.navigateToSystem(.backup)
            },
            QuickAppItem(id: "usbCopy", title: "USB 拷贝", icon: "cable.connector.horizontal", top: Color(red: 0.220, green: 0.640, blue: 0.960), bot: Color(red: 0.145, green: 0.388, blue: 0.922), adminOnly: true) {
                appState.navigateToSystem(.usbCopy)
            },
            QuickAppItem(id: "disks", title: "磁盘管理", icon: "internaldrive.fill", top: Color(red: 0.796, green: 0.835, blue: 0.882), bot: Color(red: 0.392, green: 0.455, blue: 0.545), adminOnly: true) {
                appState.navigateToSystem(.disks)
            },
            QuickAppItem(id: "ups", title: "UPS 保护", icon: "bolt.fill", top: Color(red: 0.984, green: 0.749, blue: 0.141), bot: Color(red: 0.706, green: 0.325, blue: 0.035), adminOnly: true) {
                appState.navigateToSystem(.ups)
            },
            QuickAppItem(id: "logs", title: "运行日志", icon: "doc.text.magnifyingglass", top: Color(red: 0.200, green: 0.255, blue: 0.333), bot: Color(red: 0.059, green: 0.090, blue: 0.165), adminOnly: true) {
                appState.navigateToSystem(.logs)
            }
        ]

        let visibleItems = allItems.filter { !$0.adminOnly || appState.isAdmin }
        let columns = Array(repeating: GridItem(.flexible(), spacing: 8), count: 4)

        return HDCard(padding: 14) {
            VStack(alignment: .leading, spacing: 12) {
                HStack {
                    Text("常用功能")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(HDTheme.fg)
                    Spacer()
                    Text("直达模块")
                        .font(.caption)
                        .foregroundStyle(HDTheme.fgTertiary)
                }

                LazyVGrid(columns: columns, spacing: 14) {
                    ForEach(visibleItems) { item in
                        Button(action: item.action) {
                            VStack(spacing: 6) {
                                HDSquircleIcon(
                                    systemName: item.icon,
                                    topColor: item.top,
                                    bottomColor: item.bot,
                                    size: 48
                                )
                                Text(item.title)
                                    .font(.caption2.weight(.medium))
                                    .foregroundStyle(HDTheme.fgSecondary)
                                    .lineLimit(1)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
    }

    private var containerSummaryCard: some View {
        Button {
            appState.selectedTab = .docker
        } label: {
            HDCard {
                HStack {
                    HStack(spacing: 10) {
                        Image(systemName: "shippingbox.fill")
                            .font(.title3)
                            .foregroundStyle(HDTheme.accent)
                            .frame(width: 36, height: 36)
                            .background(HDTheme.accent.opacity(0.12))
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Docker 容器与栈")
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Text("\(appState.dockerState?.stacks?.count ?? 0) 个 Compose 栈 · 点击进入运维")
                                .font(.caption)
                                .foregroundStyle(HDTheme.fgSecondary)
                        }
                    }
                    Spacer()
                    HDStatusPill(
                        text: "\(runningContainersCount)/\(totalContainersCount) 运行",
                        tone: runningContainersCount > 0 ? .success : .neutral,
                        dot: true
                    )
                }
            }
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Global Search Sheet

private struct GlobalSearchSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss

    @State private var query = ""
    @State private var fileResults: [FileItem] = []
    @State private var isSearching = false
    @State private var searchTask: Task<Void, Never>?

    private var matchingContainers: [ContainerItem] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return [] }
        return (appState.dockerState?.containers ?? []).filter {
            $0.name.lowercased().contains(q) || $0.image.lowercased().contains(q)
        }
    }

    var body: some View {
        NavigationStack {
            List {
                if !matchingContainers.isEmpty {
                    Section("容器") {
                        ForEach(matchingContainers) { ctr in
                            Button {
                                dismiss()
                                appState.selectedTab = .docker
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(ctr.name)
                                            .font(.subheadline.weight(.semibold))
                                        Text(ctr.image)
                                            .font(.caption.monospaced())
                                            .foregroundStyle(HDTheme.fgSecondary)
                                            .lineLimit(1)
                                    }
                                    Spacer()
                                    HDStatusPill(
                                        text: ctr.isRunning ? "运行中" : "已停止",
                                        tone: ctr.isRunning ? .success : .neutral
                                    )
                                }
                            }
                            .foregroundStyle(HDTheme.fg)
                        }
                    }
                }

                if !fileResults.isEmpty {
                    Section("文件") {
                        ForEach(fileResults) { file in
                            Button {
                                dismiss()
                                appState.navigateToFile(file)
                            } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: file.isDir ? "folder.fill" : "doc.fill")
                                        .foregroundStyle(HDTheme.accent)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(file.name)
                                            .font(.subheadline.weight(.medium))
                                            .lineLimit(1)
                                        Text(file.relPath)
                                            .font(.caption2.monospaced())
                                            .foregroundStyle(HDTheme.fgTertiary)
                                            .lineLimit(1)
                                    }
                                }
                            }
                            .foregroundStyle(HDTheme.fg)
                        }
                    }
                }

                if query.trimmingCharacters(in: .whitespaces).isEmpty {
                    Section("快捷跳转") {
                        Button("浏览文件空间") { dismiss(); appState.selectedTab = .files }
                        if appState.isAdmin {
                            Button("管理 Docker 容器与栈") { dismiss(); appState.selectedTab = .docker }
                            Button("查看资源与保护曲线") { dismiss(); appState.selectedTab = .monitor }
                            Button("查看 NixOS 世代与更新") { dismiss(); appState.navigateToSystem(.updates) }
                        }
                    }
                } else if !isSearching && fileResults.isEmpty && matchingContainers.isEmpty {
                    ContentUnavailableView.search(text: query)
                }
            }
            .navigationTitle("全局搜索")
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜索文件、容器或镜像")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .onChange(of: query) { _, newValue in
                searchTask?.cancel()
                let trimmed = newValue.trimmingCharacters(in: .whitespaces)
                guard !trimmed.isEmpty, !appState.isDemo else {
                    fileResults = []
                    isSearching = false
                    return
                }
                isSearching = true
                searchTask = Task {
                    try? await Task.sleep(for: .milliseconds(260))
                    guard !Task.isCancelled else { return }
                    let found = (try? await appState.api.searchFiles(query: trimmed)) ?? []
                    if !Task.isCancelled {
                        fileResults = found
                        isSearching = false
                    }
                }
            }
        }
    }
}

// MARK: - Task Center Sheet

private struct TasksSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Group {
                if appState.tasks.isEmpty {
                    ContentUnavailableView(
                        "暂无后台任务",
                        systemImage: "checklist",
                        description: Text("文件传输、数据备份、容器操作与系统升级进度将在此实时显示")
                    )
                } else {
                    List(appState.tasks) { task in
                        VStack(alignment: .leading, spacing: 8) {
                            HStack {
                                Text(task.title)
                                    .font(.subheadline.weight(.semibold))
                                    .lineLimit(2)
                                Spacer()
                                statusPill(for: task)
                            }
                            if task.canRetry == true {
                                Button("重试未完成项") {
                                    Task {
                                        do { try await appState.api.controlTask(id: task.id, action: "retry") }
                                        catch { appState.showToast(error.localizedDescription, isError: true) }
                                    }
                                }
                            }
                            if let count = task.itemCount { Text("\(task.doneItems ?? 0) / \(count) 项").font(.caption2) }
                            if task.isActive {
                                HDProgressBar(
                                    progress: (task.progress ?? 0) / 100.0,
                                    colors: [HDTheme.accent, HDTheme.cyan],
                                    height: 5
                                )
                                HStack {
                                    if let total = task.totalBytes, total > 0 {
                                        Text("\(HDFormat.bytes(task.doneBytes)) / \(HDFormat.bytes(total))")
                                            .font(.caption2.monospaced())
                                            .foregroundStyle(HDTheme.fgSecondary)
                                    }
                                    Spacer()
                                    if task.paused != true, let bps = task.speedBps, bps > 0 {
                                        Text(HDFormat.speed(bps))
                                            .font(.caption2.monospaced())
                                            .foregroundStyle(HDTheme.accent)
                                    }
                                    if task.canPause == true {
                                        Button(task.paused == true ? "继续" : "暂停") {
                                            Task {
                                                do { try await appState.api.controlTask(id: task.id, action: task.paused == true ? "resume" : "pause") }
                                                catch { appState.showToast(error.localizedDescription, isError: true) }
                                            }
                                        }
                                    }
                                    if task.canCancel == true {
                                        Button("取消", role: .destructive) {
                                            Task {
                                                do {
                                                    try await appState.api.cancelTask(id: task.id)
                                                    appState.showToast("已请求取消任务")
                                                } catch { appState.showToast(error.localizedDescription, isError: true) }
                                            }
                                        }
                                        .font(.caption.weight(.semibold))
                                    }
                                }
                            } else if let created = task.createdAt {
                                Text(HDFormat.shortTimestamp(created))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                    .buttonStyle(.borderless)
                    .listStyle(.insetGrouped)
                }
            }
            .navigationTitle("任务与通知")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("完成") { dismiss() }
                }
            }
        }
    }

    private func statusPill(for task: WorkspaceTask) -> some View {
        if task.paused == true { return HDStatusPill(text: "已暂停", tone: .neutral) }
        switch task.status {
        case "running", "queued":
            let pct = Int((task.progress ?? 0).rounded())
            return HDStatusPill(text: pct > 0 ? "\(pct)%" : "执行中", tone: .accent)
        case "success":
            return HDStatusPill(text: "已完成", tone: .success)
        case "error":
            return HDStatusPill(text: "失败", tone: .danger)
        case "canceled":
            return HDStatusPill(text: "已取消", tone: .neutral)
        default:
            return HDStatusPill(text: task.status, tone: .neutral)
        }
    }
}
