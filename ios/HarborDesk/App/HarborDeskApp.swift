import SwiftUI

@main
struct HarborDeskApp: App {
    @UIApplicationDelegateAdaptor(MobileDelegate.self) private var delegate
    @State private var appState = AppState()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(appState)
                .onAppear { delegate.app = appState }
                .preferredColorScheme(appState.appearance.colorScheme)
                .tint(HDTheme.accent)
        }
    }
}

private struct RootView: View {
    @Environment(AppState.self) private var appState
    @Environment(\.scenePhase) private var phase
    @AppStorage("hd.lock") private var lock = false
    @State private var unlocked = false

    var body: some View {
        ZStack(alignment: .bottom) {
            Group {
                if appState.isBootstrapping {
                    ZStack {
                        HDPageBackground()
                        VStack(spacing: 14) {
                            HDSquircleIcon(
                                systemName: "externaldrive.connected.to.line.below.fill",
                                topColor: Color(red: 0.376, green: 0.647, blue: 0.980),
                                bottomColor: Color(red: 0.114, green: 0.306, blue: 0.847),
                                size: 64
                            )
                            Text("HarborDesk")
                                .font(.title3.weight(.bold))
                                .foregroundStyle(HDTheme.fg)
                            ProgressView()
                                .tint(HDTheme.accent)
                        }
                    }
                } else if appState.isAuthenticated && lock && !unlocked {
                    Button("验证身份并解锁") {
                        Task { unlocked = await BiometricAuth.authenticate(reason: "访问 NAS 文件与敏感目录") }
                    }
                } else if appState.isAuthenticated {
                    MainTabView()
                } else {
                    LoginView()
                }
            }

            if let toast = appState.toastMessage {
                HStack(spacing: 8) {
                    Image(systemName: appState.toastIsError ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                        .foregroundStyle(appState.toastIsError ? HDTheme.danger : HDTheme.success)
                    Text(toast)
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(HDTheme.fg)
                        .lineLimit(2)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
                .background(.ultraThinMaterial)
                .clipShape(Capsule())
                .overlay(Capsule().stroke(HDTheme.border, lineWidth: 1))
                .shadow(color: .black.opacity(0.14), radius: 12, x: 0, y: 6)
                .padding(.horizontal, 20)
                .padding(.bottom, appState.isAuthenticated ? 64 : 24)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .onChange(of: phase) { _, state in if state == .background { unlocked = false } }
        .task(id: "\(appState.isAuthenticated)-\(appState.activeProfile.id)-\(phase)-\(lock)-\(unlocked)") {
            if phase == .active && appState.isAuthenticated && (!lock || unlocked) && !appState.isDemo {
                await MobileTools.sync(appState)
            }
        }
        .animation(.spring(duration: 0.28), value: appState.toastMessage)
        .task {
            await appState.bootstrapSession()
        }
    }
}
