import Charts
import SwiftUI

private enum MetricsRange: Int, CaseIterable, Identifiable {
    case oneHour = 1
    case sixHours = 6
    case oneDay = 24
    case sevenDays = 168
    case thirtyDays = 720

    var id: Int { rawValue }

    var label: String {
        switch self {
        case .oneHour: return "1h"
        case .sixHours: return "6h"
        case .oneDay: return "24h"
        case .sevenDays: return "7d"
        case .thirtyDays: return "30d"
        }
    }
}

struct MonitorView: View {
    @Environment(AppState.self) private var appState

    @State private var range: MetricsRange = .oneHour
    @State private var points: [MetricsPoint] = []
    @State private var isLoading: Bool = false
    @State private var loadError: String?

    private var latestPoint: MetricsPoint? { points.last }

    private func formatBpsAxis(_ bps: Double) -> String {
        if bps >= 1024 * 1024 {
            return String(format: "%.1fM", bps / (1024 * 1024))
        }
        if bps >= 1024 {
            return String(format: "%.0fK", bps / 1024)
        }
        return String(format: "%.0fB", bps)
    }

    var body: some View {
        NavigationStack {
            ZStack {
                HDPageBackground()

                ScrollView {
                    VStack(spacing: 12) {
                        headerBar
                        cpuMemoryChartCard
                        networkChartCard
                        diskIOChartCard
                        hardwareThermalCard
                        protectionStrip
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .padding(.bottom, 24)
                }
                .refreshable {
                    await reloadAll()
                }
            }
            .toolbar(.hidden, for: .navigationBar)
            .task(id: range) {
                await reloadAll()
            }
        }
    }

    private var headerBar: some View {
        HStack {
            VStack(alignment: .leading, spacing: 2) {
                Text("资源与保护")
                    .font(.title2.weight(.bold))
                    .foregroundStyle(HDTheme.fg)
                Text("SQLite 历史采样 · \(points.count) 个数据点")
                    .font(.caption)
                    .foregroundStyle(HDTheme.fgSecondary)
            }
            Spacer()
            HStack(spacing: 2) {
                ForEach(MetricsRange.allCases) { opt in
                    let active = range == opt
                    Button {
                        range = opt
                    } label: {
                        Text(opt.label)
                            .font(.caption.monospaced().weight(active ? .bold : .medium))
                            .padding(.horizontal, 9)
                            .padding(.vertical, 6)
                            .background(active ? HDTheme.accent : Color.clear)
                            .foregroundStyle(active ? .white : HDTheme.fgSecondary)
                            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(3)
            .background(HDTheme.card)
            .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
        }
    }

    private var cpuMemoryChartCard: some View {
        HDCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("CPU 与内存负载")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(HDTheme.fg)
                    Spacer()
                    HStack(spacing: 10) {
                        Text("CPU \(latestPoint?.cpuPct.map { String(format: "%.0f%%", $0) } ?? "—")")
                            .foregroundStyle(HDTheme.accent)
                        Text("内存 \(latestPoint?.memPct.map { String(format: "%.0f%%", $0) } ?? "—")")
                            .foregroundStyle(HDTheme.purple)
                    }
                    .font(.caption.monospaced().weight(.semibold))
                }

                if points.isEmpty {
                    emptyChartPlaceholder
                } else {
                    Chart(points) { pt in
                        if let cpu = pt.cpuPct {
                            AreaMark(
                                x: .value("时间", pt.date),
                                y: .value("CPU", cpu)
                            )
                            .foregroundStyle(HDTheme.accent.opacity(0.16))
                            .interpolationMethod(.catmullRom)

                            LineMark(
                                x: .value("时间", pt.date),
                                y: .value("CPU", cpu),
                                series: .value("指标", "CPU")
                            )
                            .foregroundStyle(HDTheme.accent)
                            .lineStyle(StrokeStyle(lineWidth: 2))
                            .interpolationMethod(.catmullRom)
                        }
                        if let mem = pt.memPct {
                            LineMark(
                                x: .value("时间", pt.date),
                                y: .value("内存", mem),
                                series: .value("指标", "内存")
                            )
                            .foregroundStyle(HDTheme.purple)
                            .lineStyle(StrokeStyle(lineWidth: 1.8, dash: [4, 2]))
                            .interpolationMethod(.catmullRom)
                        }
                    }
                    .chartYScale(domain: 0...100)
                    .chartXAxis(.hidden)
                    .chartYAxis {
                        AxisMarks(position: .leading, values: [0, 50, 100]) { val in
                            AxisGridLine().foregroundStyle(HDTheme.border)
                            AxisValueLabel {
                                if let n = val.as(Int.self) {
                                    Text("\(n)%").font(.caption2.monospaced()).foregroundStyle(HDTheme.fgTertiary)
                                }
                            }
                        }
                    }
                    .frame(height: 120)
                }
            }
        }
    }

    private var networkChartCard: some View {
        HDCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("网络吞吐量")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(HDTheme.fg)
                    Spacer()
                    HStack(spacing: 8) {
                        Text("↓\(HDFormat.speed(latestPoint?.netRxBps))")
                            .foregroundStyle(HDTheme.success)
                        Text("↑\(HDFormat.speed(latestPoint?.netTxBps))")
                            .foregroundStyle(HDTheme.accent)
                    }
                    .font(.caption.monospaced().weight(.semibold))
                }

                if points.isEmpty {
                    emptyChartPlaceholder
                } else {
                    Chart(points) { pt in
                        if let rx = pt.netRxBps {
                            AreaMark(
                                x: .value("时间", pt.date),
                                y: .value("下载", rx)
                            )
                            .foregroundStyle(HDTheme.success.opacity(0.18))
                            .interpolationMethod(.catmullRom)

                            LineMark(
                                x: .value("时间", pt.date),
                                y: .value("下载", rx),
                                series: .value("方向", "下载")
                            )
                            .foregroundStyle(HDTheme.success)
                            .lineStyle(StrokeStyle(lineWidth: 2))
                            .interpolationMethod(.catmullRom)
                        }

                        if let tx = pt.netTxBps {
                            LineMark(
                                x: .value("时间", pt.date),
                                y: .value("上传", tx),
                                series: .value("方向", "上传")
                            )
                            .foregroundStyle(HDTheme.accent)
                            .lineStyle(StrokeStyle(lineWidth: 1.7))
                            .interpolationMethod(.catmullRom)
                        }
                    }
                    .chartXAxis(.hidden)
                    .chartYAxis {
                        AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { val in
                            AxisGridLine().foregroundStyle(HDTheme.border)
                            AxisValueLabel {
                                if let n = val.as(Double.self) {
                                    Text(formatBpsAxis(n)).font(.caption2.monospaced()).foregroundStyle(HDTheme.fgTertiary)
                                }
                            }
                        }
                    }
                    .frame(height: 112)
                }
            }
        }
    }

    private var diskIOChartCard: some View {
        HDCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("磁盘读写 I/O")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(HDTheme.fg)
                    Spacer()
                    Text("读 \(HDFormat.speed(latestPoint?.diskReadBps)) · 写 \(HDFormat.speed(latestPoint?.diskWriteBps))")
                        .font(.caption2.monospaced())
                        .foregroundStyle(HDTheme.fgSecondary)
                }

                if points.isEmpty {
                    emptyChartPlaceholder
                } else {
                    Chart(points) { pt in
                        if let readBps = pt.diskReadBps {
                            LineMark(
                                x: .value("时间", pt.date),
                                y: .value("读", readBps),
                                series: .value("IO", "读")
                            )
                            .foregroundStyle(HDTheme.cyan)
                            .lineStyle(StrokeStyle(lineWidth: 2))
                            .interpolationMethod(.catmullRom)
                        }
                        if let writeBps = pt.diskWriteBps {
                            LineMark(
                                x: .value("时间", pt.date),
                                y: .value("写", writeBps),
                                series: .value("IO", "写")
                            )
                            .foregroundStyle(HDTheme.warning)
                            .lineStyle(StrokeStyle(lineWidth: 1.8))
                            .interpolationMethod(.catmullRom)
                        }
                    }
                    .chartXAxis(.hidden)
                    .chartYAxis {
                        AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { val in
                            AxisGridLine().foregroundStyle(HDTheme.border)
                            AxisValueLabel {
                                if let n = val.as(Double.self) {
                                    Text(formatBpsAxis(n)).font(.caption2.monospaced()).foregroundStyle(HDTheme.fgTertiary)
                                }
                            }
                        }
                    }
                    .frame(height: 100)
                }
            }
        }
    }

    private var hardwareThermalCard: some View {
        HDCard {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("硬件传感器")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(HDTheme.fg)
                    Spacer()
                    Text(appState.hardware?.cpuModel ?? "x86_64 主机")
                        .font(.caption2)
                        .foregroundStyle(HDTheme.fgTertiary)
                        .lineLimit(1)
                }

                HStack(spacing: 8) {
                    sensorTile(
                        value: appState.hardware?.cpuTempC.map { "\(Int($0.rounded()))°C" } ?? "—",
                        label: "CPU 温度"
                    )
                    sensorTile(
                        value: appState.hardware?.fans?.first.map { "\($0.rpm)" } ?? "—",
                        label: "风扇 RPM"
                    )
                    sensorTile(
                        value: latestPoint?.diskTempC.map { "\(Int($0.rounded()))°C" }
                            ?? appState.hardware?.disks?.first?.tempC.map { "\(Int($0.rounded()))°C" }
                            ?? "—",
                        label: "磁盘温度"
                    )
                }
            }
        }
    }

    private func sensorTile(value: String, label: String) -> some View {
        VStack(spacing: 4) {
            Text(value)
                .font(.callout.monospaced().weight(.bold))
                .foregroundStyle(HDTheme.fg)
            Text(label)
                .font(.caption2)
                .foregroundStyle(HDTheme.fgTertiary)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 10)
        .background(HDTheme.surfaceSecondary)
        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    // 3-Card Security & Protection Overview (Backup / UPS / SnapRAID)
    private var protectionStrip: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("安全与保护概览")
                .font(.caption.weight(.semibold))
                .foregroundStyle(HDTheme.fgTertiary)
                .padding(.horizontal, 4)

            HStack(spacing: 8) {
                Button {
                    appState.navigateToSystem(.backup)
                } label: {
                    HDCard(padding: 11) {
                        VStack(alignment: .leading, spacing: 6) {
                            let bk = appState.infra?.backup
                            let bkAlert = bk?.lastStatus == "error" || bk?.needsAttention == true || (bk?.overdueCount ?? 0) > 0 || (bk?.unhealthyCount ?? 0) > 0
                            HDStatusPill(
                                text: bkAlert ? "需关注" : ((bk?.jobCount ?? 0) > 0 ? "正常" : "待配置"),
                                tone: bkAlert ? .danger : ((bk?.jobCount ?? 0) > 0 ? .success : .neutral)
                            )
                            Text("数据备份")
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Text("\(bk?.jobCount ?? 0) 个任务")
                                .font(.caption2)
                                .foregroundStyle(HDTheme.fgSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .buttonStyle(.plain)

                Button {
                    appState.navigateToSystem(.ups)
                } label: {
                    HDCard(padding: 11) {
                        VStack(alignment: .leading, spacing: 6) {
                            let ups = appState.infra?.ups
                            let upsTone: HDPillTone = {
                                guard ups?.enabled == true else { return .neutral }
                                switch ups?.state {
                                case "online": return .success
                                case "low_battery", "unreachable": return .danger
                                case "on_battery": return .warning
                                default: return .neutral
                                }
                            }()
                            let upsBadge = ups?.enabled != true
                                ? "未启用"
                                : (ups?.state == "unreachable" ? "中断" : (ups?.chargePct.map { "\(Int($0.rounded()))%" } ?? "在线"))
                            let upsSub: String = {
                                guard ups?.enabled == true else { return "NUT 服务" }
                                switch ups?.state {
                                case "online": return "市电在线"
                                case "on_battery": return "电池供电"
                                case "low_battery": return "电量告急"
                                case "unreachable": return "通信中断"
                                default: return "状态未知"
                                }
                            }()
                            HDStatusPill(text: upsBadge, tone: upsTone)
                            Text("UPS 保护")
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Text(upsSub)
                                .font(.caption2)
                                .foregroundStyle(HDTheme.fgSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .buttonStyle(.plain)

                Button {
                    appState.navigateToSystem(.disks)
                } label: {
                    HDCard(padding: 11) {
                        VStack(alignment: .leading, spacing: 6) {
                            let sr = appState.infra?.snapraid
                            HDStatusPill(
                                text: sr?.installed == true ? (sr?.ok == false ? "需关注" : "就绪") : "可选",
                                tone: sr?.installed == true ? (sr?.ok == false ? .warning : .success) : .neutral
                            )
                            Text("SnapRAID")
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                            Text(sr?.installed == true ? (sr?.operation ?? "校验保护") : "磁盘健康")
                                .font(.caption2)
                                .foregroundStyle(HDTheme.fgSecondary)
                                .lineLimit(1)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .buttonStyle(.plain)
            }
        }
    }

    private var emptyChartPlaceholder: some View {
        HStack {
            Spacer()
            if isLoading {
                ProgressView()
            } else if let loadError {
                Text("读取失败：\(loadError)")
                    .font(.caption)
                    .foregroundStyle(HDTheme.danger)
            } else {
                Text("暂无历史采样数据")
                    .font(.caption)
                    .foregroundStyle(HDTheme.fgTertiary)
            }
            Spacer()
        }
        .frame(height: 92)
    }

    private func reloadAll() async {
        isLoading = true
        defer { isLoading = false }
        let api = appState.api
        let hours = range.rawValue
        async let hwTask = try? api.fetchHardware()
        async let infraTask = try? api.fetchInfraStatus()

        do {
            let history = try await api.fetchMetricsHistory(hours: hours)
            let (hardware, infra) = await (hwTask, infraTask)
            guard appState.api === api, range.rawValue == hours, !Task.isCancelled else { return }
            points = history.points ?? []
            loadError = nil
            if let hardware { appState.hardware = hardware }
            if let infra { appState.infra = infra }
        } catch {
            guard appState.api === api, range.rawValue == hours, !Task.isCancelled else { return }
            loadError = error.localizedDescription
        }
    }
}
