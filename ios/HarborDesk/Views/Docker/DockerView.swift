import SwiftUI

private enum DockerSubTab: String, CaseIterable, Identifiable {
    case containers = "容器"
    case stacks = "Compose 栈"
    case images = "镜像"
    case resources = "网络与卷"

    var id: String { rawValue }
}

struct DockerView: View {
    @Environment(AppState.self) private var appState
    @Environment(\.openURL) private var openURL

    @State private var subTab: DockerSubTab = .containers
    @State private var searchText: String = ""
    @State private var busyIds: Set<String> = []
    @State private var logContainer: ContainerItem?
    @State private var showPruneConfirm: Bool = false

    private var containers: [ContainerItem] {
        let all = appState.dockerState?.containers ?? []
        let q = searchText.trimmingCharacters(in: .whitespaces).lowercased()
        let filtered = q.isEmpty ? all : all.filter {
            $0.name.lowercased().contains(q) || $0.image.lowercased().contains(q)
        }
        return filtered.sorted { a, b in
            if a.isRunning != b.isRunning { return a.isRunning }
            return a.name.localizedStandardCompare(b.name) == .orderedAscending
        }
    }

    private var stacks: [StackItem] {
        let all = appState.dockerState?.stacks ?? []
        let q = searchText.trimmingCharacters(in: .whitespaces).lowercased()
        return q.isEmpty ? all : all.filter { $0.name.lowercased().contains(q) }
    }

    private var images: [DockerImageItem] {
        let all = appState.dockerState?.images ?? []
        let q = searchText.trimmingCharacters(in: .whitespaces).lowercased()
        return q.isEmpty ? all : all.filter {
            ($0.repository ?? "").lowercased().contains(q) || ($0.tag ?? "").lowercased().contains(q)
        }
    }

    private var runningCount: Int {
        (appState.dockerState?.containers ?? []).filter(\.isRunning).count
    }

    private var stoppedCount: Int {
        (appState.dockerState?.containers ?? []).count - runningCount
    }

    var body: some View {
        NavigationStack {
            ZStack {
                HDPageBackground()

                VStack(spacing: 0) {
                    header
                    subTabChips
                    ScrollView {
                        VStack(spacing: 10) {
                            switch subTab {
                            case .containers:
                                containersList
                            case .stacks:
                                stacksList
                            case .images:
                                imagesList
                            case .resources:
                                resourcesList
                            }
                        }
                        .padding(.horizontal, 16)
                        .padding(.top, 8)
                        .padding(.bottom, 24)
                    }
                    .refreshable {
                        await refreshDocker()
                    }
                }
            }
            .toolbar(.hidden, for: .navigationBar)
            .task {
                await refreshDocker(fresh: appState.dockerState != nil)
            }
            .sheet(item: $logContainer) { ctr in
                ContainerLogsSheet(container: ctr)
                    .presentationDetents([.medium, .large])
                    .presentationDragIndicator(.visible)
            }
            .confirmationDialog("清理未使用的悬空镜像？", isPresented: $showPruneConfirm, titleVisibility: .visible) {
                Button("清理未使用镜像", role: .destructive) {
                    Task {
                        do {
                            try await appState.api.pruneImages()
                            appState.showToast("已提交镜像清理任务")
                            await refreshDocker()
                        } catch {
                            appState.showToast(error.localizedDescription, isError: true)
                        }
                    }
                }
            }
        }
    }

    private var header: some View {
        VStack(spacing: 10) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("容器与栈")
                        .font(.title2.weight(.bold))
                        .foregroundStyle(HDTheme.fg)
                    HStack(spacing: 6) {
                        Circle()
                            .fill(appState.dockerState?.info?.connected == false ? HDTheme.warning : HDTheme.success)
                            .frame(width: 7, height: 7)
                        Text("\(runningCount) 运行中 · \(stoppedCount) 已停止 · \(appState.dockerState?.stacks?.count ?? 0) 栈")
                            .font(.caption)
                            .foregroundStyle(HDTheme.fgSecondary)
                    }
                }
                Spacer()
                if subTab == .images {
                    Button {
                        showPruneConfirm = true
                    } label: {
                        Image(systemName: "trash")
                            .font(.body.weight(.medium))
                            .foregroundStyle(HDTheme.danger)
                            .frame(width: 40, height: 40)
                            .background(HDTheme.card)
                            .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
                            .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
                    }
                    .accessibilityLabel("清理未使用镜像")
                }
            }

            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.footnote)
                    .foregroundStyle(HDTheme.fgTertiary)
                TextField("搜索容器、栈或镜像名…", text: $searchText)
                    .font(.subheadline)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if !searchText.isEmpty {
                    Button { searchText = "" } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundStyle(HDTheme.fgTertiary)
                    }
                }
            }
            .padding(.horizontal, 12)
            .frame(height: 40)
            .background(HDTheme.card)
            .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 8)
    }

    private var subTabChips: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(DockerSubTab.allCases) { tab in
                    let active = subTab == tab
                    Button {
                        subTab = tab
                    } label: {
                        Text(tabLabel(tab))
                            .font(.caption.weight(.semibold))
                            .padding(.horizontal, 13)
                            .frame(height: 34)
                            .background(active ? HDTheme.accent : HDTheme.card)
                            .foregroundStyle(active ? .white : HDTheme.fgSecondary)
                            .clipShape(Capsule())
                            .overlay(Capsule().stroke(active ? Color.clear : HDTheme.border, lineWidth: 1))
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 4)
        }
    }

    private func tabLabel(_ tab: DockerSubTab) -> String {
        switch tab {
        case .containers: return "容器 (\(appState.dockerState?.containers?.count ?? 0))"
        case .stacks: return "Compose 栈 (\(appState.dockerState?.stacks?.count ?? 0))"
        case .images: return "镜像 (\(appState.dockerState?.images?.count ?? 0))"
        case .resources: return "网络与卷"
        }
    }

    @ViewBuilder
    private var containersList: some View {
        if containers.isEmpty {
            ContentUnavailableView("暂无容器", systemImage: "shippingbox", description: Text("下拉刷新以同步 Docker 容器状态"))
                .padding(.top, 48)
        } else {
            ForEach(containers) { ctr in
                HDCard(padding: 14) {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack(alignment: .top, spacing: 8) {
                            Circle()
                                .fill(ctr.isRunning ? HDTheme.success : HDTheme.fgTertiary)
                                .frame(width: 8, height: 8)
                                .padding(.top, 5)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(ctr.name)
                                    .font(.subheadline.weight(.bold))
                                    .foregroundStyle(HDTheme.fg)
                                    .lineLimit(1)
                                Text(ctr.image)
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                                    .lineLimit(1)
                            }
                            Spacer()
                            HDStatusPill(
                                text: ctr.isRunning ? "运行中" : "已停止",
                                tone: ctr.isRunning ? .success : .neutral
                            )
                        }

                        if ctr.isRunning {
                            HStack(spacing: 14) {
                                if let cpu = ctr.cpu {
                                    Text(String(format: "CPU %.1f%%", cpu))
                                }
                                if let mem = ctr.memory {
                                    Text("RAM \(HDFormat.memoryMB(mem))")
                                }
                                Text(ctr.status)
                                    .lineLimit(1)
                            }
                            .font(.caption2.monospaced())
                            .foregroundStyle(HDTheme.fgSecondary)
                        }

                        // Action Bar (Tap Port to open Web UI in Safari, Start/Stop, Logs, Restart)
                        Divider()
                        HStack(spacing: 8) {
                            if let firstPort = ctr.openablePorts.first, ctr.isRunning {
                                Button {
                                    openPortInSafari(firstPort)
                                } label: {
                                    Label(":\(firstPort)", systemImage: "safari")
                                        .font(.caption.weight(.semibold))
                                        .frame(maxWidth: .infinity)
                                        .frame(height: 36)
                                        .background(HDTheme.accent.opacity(0.13))
                                        .foregroundStyle(HDTheme.accent)
                                        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                }
                            }

                            Button {
                                Task { await runContainerAction(ctr, action: ctr.isRunning ? "stop" : "start") }
                            } label: {
                                Label(ctr.isRunning ? "停止" : "启动", systemImage: ctr.isRunning ? "stop.fill" : "play.fill")
                                    .font(.caption.weight(.semibold))
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 36)
                                    .background(ctr.isRunning ? HDTheme.surfaceSecondary : HDTheme.accent.opacity(0.13))
                                    .foregroundStyle(ctr.isRunning ? HDTheme.fg : HDTheme.accent)
                                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                            .disabled(busyIds.contains(ctr.id))

                            Button {
                                logContainer = ctr
                            } label: {
                                Label("日志", systemImage: "text.alignleft")
                                    .font(.caption.weight(.medium))
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 36)
                                    .background(HDTheme.surfaceSecondary)
                                    .foregroundStyle(HDTheme.fg)
                                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }

                            if ctr.isRunning {
                                Button {
                                    Task { await runContainerAction(ctr, action: "restart") }
                                } label: {
                                    Label("重启", systemImage: "arrow.clockwise")
                                        .font(.caption.weight(.medium))
                                        .frame(maxWidth: .infinity)
                                        .frame(height: 36)
                                        .background(HDTheme.surfaceSecondary)
                                        .foregroundStyle(HDTheme.fg)
                                        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                }
                                .disabled(busyIds.contains(ctr.id))
                            }
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var stacksList: some View {
        if stacks.isEmpty {
            ContentUnavailableView("暂无 Compose 栈", systemImage: "square.stack.3d.up")
                .padding(.top, 48)
        } else {
            ForEach(stacks) { stack in
                HDCard(padding: 14) {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(stack.name)
                                        .font(.subheadline.weight(.bold))
                                        .foregroundStyle(HDTheme.fg)
                                    if stack.updateAvailable == true {
                                        HDStatusPill(text: "有更新", tone: .warning)
                                    }
                                }
                                Text("服务 \(stack.running ?? 0)/\(stack.services ?? 0) · CPU \(stack.cpu.map { String(format: "%.1f%%", $0) } ?? "—") · 内存 \(HDFormat.memoryMB(stack.memory))")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgSecondary)
                            }
                            Spacer()
                            HDStatusPill(
                                text: stack.isRunning ? "运行中" : (stack.status ?? "已停止"),
                                tone: stack.isRunning ? .success : .neutral
                            )
                        }

                        Divider()
                        HStack(spacing: 8) {
                            Button {
                                Task { await runStackAction(stack, action: stack.isRunning ? "stop" : "start") }
                            } label: {
                                Label(stack.isRunning ? "停止" : "启动", systemImage: stack.isRunning ? "stop.fill" : "play.fill")
                                    .font(.caption.weight(.semibold))
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 36)
                                    .background(HDTheme.accent.opacity(0.13))
                                    .foregroundStyle(HDTheme.accent)
                                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                            Button {
                                Task { await runStackAction(stack, action: "restart") }
                            } label: {
                                Label("重启", systemImage: "arrow.clockwise")
                                    .font(.caption.weight(.medium))
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 36)
                                    .background(HDTheme.surfaceSecondary)
                                    .foregroundStyle(HDTheme.fg)
                                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                            Button {
                                Task { await runStackAction(stack, action: "update") }
                            } label: {
                                Label("拉取更新", systemImage: "arrow.down.circle")
                                    .font(.caption.weight(.medium))
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 36)
                                    .background(HDTheme.surfaceSecondary)
                                    .foregroundStyle(HDTheme.fg)
                                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                            }
                        }
                        .buttonStyle(.plain)
                        .disabled(busyIds.contains("stack:\(stack.name)"))
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var imagesList: some View {
        if images.isEmpty {
            ContentUnavailableView("暂无本地镜像", systemImage: "opticaldisc")
                .padding(.top, 48)
        } else {
            HDCard(padding: 0) {
                LazyVStack(spacing: 0) {
                    ForEach(Array(images.enumerated()), id: \.element.id) { idx, img in
                        HStack {
                            VStack(alignment: .leading, spacing: 3) {
                                Text(img.repository ?? "<none>")
                                    .font(.subheadline.weight(.semibold))
                                    .foregroundStyle(HDTheme.fg)
                                    .lineLimit(1)
                                Text("\(img.tag ?? "latest") · \(HDFormat.bytes(img.size))")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgTertiary)
                            }
                            Spacer()
                            HDStatusPill(
                                text: img.inUse == true ? "使用中" : "未使用",
                                tone: img.inUse == true ? .success : .neutral
                            )
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 12)
                        if idx < images.count - 1 {
                            Divider().padding(.leading, 14)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var resourcesList: some View {
        let nets = appState.dockerState?.networks ?? []
        let vols = appState.dockerState?.volumes ?? []

        VStack(alignment: .leading, spacing: 10) {
            Text("容器网络 (\(nets.count))")
                .font(.caption.weight(.semibold))
                .foregroundStyle(HDTheme.fgTertiary)
                .padding(.horizontal, 4)

            HDCard(padding: 0) {
                ForEach(Array(nets.enumerated()), id: \.element.id) { idx, net in
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(net.name)
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Text("\(net.driver ?? "bridge") · \(net.subnet ?? "—")")
                                .font(.caption2.monospaced())
                                .foregroundStyle(HDTheme.fgTertiary)
                        }
                        Spacer()
                        Text("\(net.containers ?? 0) 容器")
                            .font(.caption.monospaced())
                            .foregroundStyle(HDTheme.fgSecondary)
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 11)
                    if idx < nets.count - 1 { Divider().padding(.leading, 14) }
                }
            }

            Text("数据卷 (\(vols.count))")
                .font(.caption.weight(.semibold))
                .foregroundStyle(HDTheme.fgTertiary)
                .padding(.horizontal, 4)
                .padding(.top, 4)

            HDCard(padding: 0) {
                ForEach(Array(vols.enumerated()), id: \.element.id) { idx, vol in
                    HStack {
                        Text(vol.name)
                            .font(.footnote.monospaced().weight(.medium))
                            .foregroundStyle(HDTheme.fg)
                            .lineLimit(1)
                        Spacer()
                        HDStatusPill(
                            text: vol.inUse == true ? "已挂载" : "空闲",
                            tone: vol.inUse == true ? .accent : .neutral
                        )
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 11)
                    if idx < vols.count - 1 { Divider().padding(.leading, 14) }
                }
            }
        }
    }

    private func openPortInSafari(_ port: String) {
        let host = appState.dockerState?.hostIp?.isEmpty == false
            ? appState.dockerState!.hostIp!
            : (appState.api.baseURL.host ?? "10.10.10.10")
        var comps = URLComponents()
        comps.scheme = "http"
        comps.host = host
        comps.port = Int(port)
        if let url = comps.url {
            openURL(url)
        }
    }

    private func refreshDocker(fresh: Bool = true) async {
        do {
            appState.dockerState = try await appState.api.fetchDockerState(fresh: fresh)
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func runContainerAction(_ ctr: ContainerItem, action: String) async {
        busyIds.insert(ctr.id)
        defer { busyIds.remove(ctr.id) }
        do {
            try await appState.api.containerAction(id: ctr.id, action: action)
            appState.showToast("已提交 \(ctr.name) \(action) 任务")
            try? await Task.sleep(for: .milliseconds(700))
            await refreshDocker(fresh: true)
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func runStackAction(_ stack: StackItem, action: String) async {
        let key = "stack:\(stack.name)"
        busyIds.insert(key)
        defer { busyIds.remove(key) }
        do {
            try await appState.api.stackAction(name: stack.name, action: action)
            appState.showToast("已提交应用栈 \(stack.name) \(action)")
            try? await Task.sleep(for: .milliseconds(800))
            await refreshDocker(fresh: true)
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }
}

private struct ContainerLogsSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss
    let container: ContainerItem

    @State private var logsText: String = "正在加载容器日志…"
    @State private var isLoading: Bool = true

    var body: some View {
        NavigationStack {
            ScrollView([.vertical, .horizontal]) {
                Text(logsText.isEmpty ? "（暂无日志输出）" : logsText)
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(Color(red: 0.85, green: 0.89, blue: 0.95))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(14)
                    .textSelection(.enabled)
            }
            .background(Color(red: 0.06, green: 0.09, blue: 0.14))
            .navigationTitle(container.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        Task { await loadLogs() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .disabled(isLoading)
                }
            }
            .task {
                await loadLogs()
            }
        }
    }

    private func loadLogs() async {
        isLoading = true
        defer { isLoading = false }
        do {
            logsText = try await appState.api.fetchContainerLogs(id: container.id)
        } catch {
            logsText = "读取日志失败：\(error.localizedDescription)"
        }
    }
}
