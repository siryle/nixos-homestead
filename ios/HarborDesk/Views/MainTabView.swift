import SwiftUI

struct MainTabView: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        @Bindable var state = appState

        ZStack(alignment: .bottom) {
            TabView(selection: $state.selectedTab) {
                HomeView()
                    .tabItem { Label(MainTab.home.title, systemImage: MainTab.home.icon) }
                    .tag(MainTab.home)

                FilesView()
                    .tabItem { Label(MainTab.files.title, systemImage: MainTab.files.icon) }
                    .tag(MainTab.files)

                if appState.isAdmin {
                    DockerView()
                        .tabItem { Label(MainTab.docker.title, systemImage: MainTab.docker.icon) }
                        .tag(MainTab.docker)

                    MonitorView()
                        .tabItem { Label(MainTab.monitor.title, systemImage: MainTab.monitor.icon) }
                        .tag(MainTab.monitor)
                }

                SystemView()
                    .tabItem { Label(MainTab.system.title, systemImage: MainTab.system.icon) }
                    .tag(MainTab.system)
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
                .padding(.bottom, 64)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .animation(.spring(duration: 0.28), value: appState.toastMessage)
    }
}
