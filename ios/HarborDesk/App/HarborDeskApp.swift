import SwiftUI

@main
struct HarborDeskApp: App {
    @State private var appState = AppState()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(appState)
                .preferredColorScheme(appState.appearance.colorScheme)
                .tint(HDTheme.accent)
        }
    }
}

private struct RootView: View {
    @Environment(AppState.self) private var appState

    var body: some View {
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
            } else if appState.isAuthenticated {
                MainTabView()
            } else {
                LoginView()
            }
        }
        .task {
            await appState.bootstrapSession()
        }
    }
}
