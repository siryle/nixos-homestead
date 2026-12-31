import SwiftUI

struct SystemView: View {
    @Environment(AppState.self) private var appState

    @State private var navPath: [SystemDestination] = []
    @State private var showPowerSheet: Bool = false
    @State private var showSignOutConfirm: Bool = false

    var body: some View {
        @Bindable var state = appState

        NavigationStack(path: $navPath) {
            List {
                // Account & Device Card
                Section {
                    HStack(spacing: 14) {
                        ZStack {
                            RoundedRectangle(cornerRadius: 16, style: .continuous)
                                .fill(
                                    LinearGradient(
                                        colors: [Color(red: 0.231, green: 0.510, blue: 0.965), Color(red: 0.114, green: 0.306, blue: 0.847)],
                                        startPoint: .topLeading,
                                        endPoint: .bottomTrailing
                                    )
                                )
                            Text(String((appState.currentUser?.username ?? "H").prefix(1)).uppercased())
                                .font(.title2.weight(.bold))
                                .foregroundStyle(.white)
                        }
                        .frame(width: 52, height: 52)

                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 8) {
                                Text(appState.currentUser?.username ?? "用户")
                                    .font(.headline)
                                HDStatusPill(
                                    text: appState.isAdmin ? "管理员" : "普通用户",
                                    tone: appState.isAdmin ? .accent : .neutral
                                )
                            }
                            let fallbackVer = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "1.6"
                            Text("\(appState.activeProfile.displayHost) · HarborDesk v\(appState.status?.version ?? fallbackVer)")
                                .font(.caption.monospaced())
                                .foregroundStyle(HDTheme.fgSecondary)
                        }
                    }
                    .padding(.vertical, 4)
                }

                // Host O&M Modules (Admin)
                if appState.isAdmin {
                    Section("系统与硬件管理") {
                        NavigationLink(value: SystemDestination.updates) {
                            rowLabel(
                                title: "NixOS 更新与世代",
                                icon: "arrow.up.circle.fill",
                                color: HDTheme.accent,
                                trailing: appState.systemOverview?.activeGen.map { "#\($0)" }
                            )
                        }
                        NavigationLink(value: SystemDestination.disks) {
                            rowLabel(
                                title: "磁盘管理与 SMART",
                                icon: "internaldrive.fill",
                                color: Color.gray,
                                trailing: appState.hardware?.disks.map { "\($0.count) 块" }
                            )
                        }
                        NavigationLink(value: SystemDestination.usbCopy) {
                            rowLabel(
                                title: "USB 拷贝与外接设备",
                                icon: "cable.connector.horizontal",
                                color: HDTheme.accent
                            )
                        }
                        NavigationLink(value: SystemDestination.backup) {
                            rowLabel(
                                title: "数据备份 (Restic / Rclone)",
                                icon: "externaldrive.badge.timemachine",
                                color: HDTheme.success,
                                trailing: appState.infra?.backup?.jobCount.map { "\($0) 任务" }
                            )
                        }
                        NavigationLink(value: SystemDestination.ups) {
                            rowLabel(
                                title: "UPS 保护 (NUT)",
                                icon: "bolt.fill",
                                color: HDTheme.warning,
                                trailing: appState.infra?.ups?.chargePct.map { "\(Int($0.rounded()))%" }
                            )
                        }
                        NavigationLink(value: SystemDestination.network) {
                            rowLabel(
                                title: "网络管理",
                                icon: "network",
                                color: HDTheme.cyan
                            )
                        }
                        NavigationLink(value: SystemDestination.smb) {
                            rowLabel(
                                title: "文件共享 (SMB3)",
                                icon: "server.rack",
                                color: Color.teal
                            )
                        }
                        NavigationLink(value: SystemDestination.logs) {
                            rowLabel(
                                title: "运行日志",
                                icon: "doc.text.magnifyingglass",
                                color: Color.indigo
                            )
                        }
                    }
                }

                // iPhone Client Settings (Pure Mobile — No Desktop Mode)
                Section("客户端设置") {
                    Picker(selection: $state.appearance) {
                        ForEach(AppAppearance.allCases) { opt in
                            Text(opt.label).tag(opt)
                        }
                    } label: {
                        rowLabel(title: "外观主题", icon: "circle.lefthalf.filled", color: HDTheme.purple)
                    }

                    if let bioName = BiometricAuth.availableName {
                        Toggle(isOn: $state.biometricEnabled) {
                            rowLabel(title: "\(bioName)快速登录", icon: "faceid", color: HDTheme.success)
                        }
                        .tint(HDTheme.accent)
                    }
                }

                Section {
                    Button("清理文件预览缓存") {
                        HarborDeskAPI.clearPreviewCache()
                        appState.showToast("已清理预览缓存")
                    }
                }

                // Power & Account Actions
                Section {
                    if appState.isAdmin && !appState.isDemo {
                        Button {
                            showPowerSheet = true
                        } label: {
                            rowLabel(title: "主机电源与重启工作台", icon: "power", color: HDTheme.danger)
                        }
                        .foregroundStyle(HDTheme.fg)
                    }

                    Button(role: .destructive) {
                        showSignOutConfirm = true
                    } label: {
                        HStack {
                            Spacer()
                            Text("退出当前账号 / 切换设备")
                                .font(.subheadline.weight(.semibold))
                            Spacer()
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(HDPageBackground())
            .navigationTitle("系统与我的")
            .navigationDestination(for: SystemDestination.self) { dest in
                switch dest {
                case .disks: DisksDetailView()
                case .usbCopy: USBCopyDetailView()
                case .backup: BackupDetailView()
                case .ups: UPSDetailView()
                case .network: NetworkDetailView()
                case .smb: SMBDetailView()
                case .updates: SystemUpdateDetailView()
                case .logs: LogsDetailView()
                }
            }
            .onAppear { consumePendingDestination() }
            .onChange(of: appState.pendingSystemDestination) { _, _ in
                consumePendingDestination()
            }
            .sheet(isPresented: $showPowerSheet) {
                PowerControlSheet()
                    .presentationDetents([.medium])
                    .presentationDragIndicator(.visible)
            }
            .confirmationDialog("确定退出当前 NAS 登录状态？", isPresented: $showSignOutConfirm, titleVisibility: .visible) {
                Button("退出登录", role: .destructive) {
                    Task { await appState.signOut() }
                }
            }
        }
    }

    private func consumePendingDestination() {
        if let dest = appState.pendingSystemDestination {
            appState.pendingSystemDestination = nil
            navPath = [dest]
        }
    }

    private func rowLabel(title: String, icon: String, color: Color, trailing: String? = nil) -> some View {
        HStack(spacing: 11) {
            ZStack {
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill(color)
                Image(systemName: icon)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(.white)
            }
            .frame(width: 28, height: 28)

            Text(title)
                .font(.subheadline.weight(.medium))
                .foregroundStyle(HDTheme.fg)

            if let trailing {
                Spacer()
                Text(trailing)
                    .font(.caption.monospaced())
                    .foregroundStyle(HDTheme.fgTertiary)
            }
        }
    }
}
