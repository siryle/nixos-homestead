import SwiftUI

struct MainTabView: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        @Bindable var state = appState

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
    }
}
