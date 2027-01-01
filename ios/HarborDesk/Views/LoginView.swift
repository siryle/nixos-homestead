import SwiftUI

struct LoginView: View {
    @Environment(AppState.self) private var appState

    @StateObject private var discovery = Discovery()
    @State private var serverURL: String = ""
    @State private var username: String = ""
    @State private var password: String = ""
    @State private var totpCode: String = ""
    @State private var showTotpField: Bool = false
    @State private var rememberPassword: Bool = false
    @State private var isLoading: Bool = false
    @State private var errorMessage: String?
    @State private var showPassword: Bool = false

    private var hasSavedPassword: Bool {
        guard appState.biometricEnabled, let url = HDFormat.normalizeServerURL(serverURL),
              appState.activeProfile.identity == ServerProfile.identity(url, username) else { return false }
        return KeychainStore.contains(account: KeychainStore.passwordKey(for: appState.activeProfile.id))
    }

    var body: some View {
        ZStack {
            HDPageBackground()

            ScrollView {
                VStack(spacing: 22) {
                    Spacer(minLength: 26)

                    // Brand Header
                    VStack(spacing: 12) {
                        HDSquircleIcon(
                            systemName: "externaldrive.connected.to.line.below.fill",
                            topColor: Color(red: 0.376, green: 0.647, blue: 0.980),
                            bottomColor: Color(red: 0.114, green: 0.306, blue: 0.847),
                            size: 68
                        )
                        VStack(spacing: 4) {
                            Text("HarborDesk")
                                .font(.title2.weight(.bold))
                                .foregroundStyle(HDTheme.fg)
                            Text("NixOS Homestead 私有云移动客户端")
                                .font(.subheadline)
                                .foregroundStyle(HDTheme.fgSecondary)
                        }
                    }

                    // Connection & Credentials Card
                    HDCard(padding: 18) {
                        VStack(spacing: 14) {
                            // Server URL
                            fieldBlock(title: "服务器地址", icon: "network") {
                                TextField("http://10.10.10.10", text: $serverURL)
                                    .keyboardType(.URL)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .font(.callout.monospaced())
                            }

                            HStack {
                                Button("查找局域网 NAS") { discovery.scan() }
                                if !discovery.urls.isEmpty {
                                    Menu("发现的设备") {
                                        ForEach(discovery.urls, id: \.self) { url in
                                            Button(url) { serverURL = url; discovery.stop() }
                                        }
                                    }
                                }
                            }.font(.footnote)
                            // Username
                            fieldBlock(title: "账号", icon: "person.fill") {
                                TextField("admin", text: $username)
                                    .textContentType(.username)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                            }

                            // Password
                            fieldBlock(title: "密码", icon: "lock.fill") {
                                HStack {
                                    if showPassword {
                                        TextField("请输入登录密码", text: $password)
                                            .textContentType(.password)
                                            .textInputAutocapitalization(.never)
                                    } else {
                                        SecureField("请输入登录密码", text: $password)
                                            .textContentType(.password)
                                    }
                                    Button {
                                        showPassword.toggle()
                                    } label: {
                                        Image(systemName: showPassword ? "eye.slash" : "eye")
                                            .font(.footnote)
                                            .foregroundStyle(HDTheme.fgTertiary)
                                    }
                                }
                            }

                            if showTotpField {
                                fieldBlock(title: "两步验证码 / 恢复码", icon: "key.fill") {
                                    TextField("6 位 TOTP 验证码", text: $totpCode)
                                        .keyboardType(.asciiCapable)
                                        .textInputAutocapitalization(.never)
                                        .autocorrectionDisabled()
                                        .font(.callout.monospaced())
                                }
                            }

                            if let bioName = BiometricAuth.availableName {
                                Toggle(isOn: $rememberPassword) {
                                    Text("保存密码以启用\(bioName)快速登录")
                                        .font(.footnote)
                                        .foregroundStyle(HDTheme.fgSecondary)
                                }
                                .tint(HDTheme.accent)
                                .padding(.top, 2)
                            }

                            if let errorMessage {
                                HStack(spacing: 8) {
                                    Image(systemName: "exclamationmark.circle.fill")
                                    Text(errorMessage)
                                        .font(.footnote)
                                        .multilineTextAlignment(.leading)
                                }
                                .foregroundStyle(HDTheme.danger)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(10)
                                .background(HDTheme.danger.opacity(0.1))
                                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                            }

                            Button {
                                Task { await submitLogin() }
                            } label: {
                                HStack(spacing: 8) {
                                    if isLoading {
                                        ProgressView()
                                            .tint(.white)
                                    }
                                    Text(isLoading ? "正在连接…" : "连接并登录")
                                        .font(.callout.weight(.semibold))
                                }
                                .frame(maxWidth: .infinity)
                                .frame(height: 48)
                                .background(HDTheme.accent)
                                .foregroundStyle(.white)
                                .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                            }
                            .disabled(isLoading || serverURL.trimmingCharacters(in: .whitespaces).isEmpty)

                            if let bioName = BiometricAuth.availableName, hasSavedPassword {
                                Button {
                                    Task { await biometricLogin() }
                                } label: {
                                    Label("使用\(bioName)快速登录", systemImage: "faceid")
                                        .font(.footnote.weight(.semibold))
                                        .frame(maxWidth: .infinity)
                                        .frame(height: 44)
                                        .background(HDTheme.surfaceSecondary)
                                        .foregroundStyle(HDTheme.fg)
                                        .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
                                }
                                .disabled(isLoading)
                            }
                        }
                    }

                    // Saved Server Chips
                    if appState.profiles.count > 1 {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("最近连接的设备（长按可移除）")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(HDTheme.fgTertiary)
                                .padding(.horizontal, 4)

                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 8) {
                                    ForEach(appState.profiles) { profile in
                                        HStack(spacing: 4) {
                                            Button {
                                                appState.selectProfile(profile)
                                                syncFieldsFromProfile()
                                            } label: {
                                                HStack(spacing: 6) {
                                                    Image(systemName: "server.rack")
                                                        .font(.caption)
                                                    Text(profile.name)
                                                        .font(.caption.weight(.semibold))
                                                    Text(profile.displayHost)
                                                        .font(.caption2.monospaced())
                                                        .foregroundStyle(HDTheme.fgTertiary)
                                                }
                                            }
                                            .foregroundStyle(HDTheme.fg)

                                            Button {
                                                appState.deleteProfile(profile)
                                                syncFieldsFromProfile()
                                                appState.showToast("已移除设备「\(profile.name)」及其保存凭据")
                                            } label: {
                                                Image(systemName: "xmark.circle.fill")
                                                    .font(.caption)
                                                    .foregroundStyle(HDTheme.fgTertiary)
                                            }
                                            .accessibilityLabel("移除设备 \(profile.name)")
                                        }
                                        .padding(.horizontal, 12)
                                        .padding(.vertical, 8)
                                        .background(HDTheme.card)
                                        .clipShape(Capsule())
                                        .overlay(Capsule().stroke(HDTheme.border, lineWidth: 1))
                                        .contextMenu {
                                            Button(role: .destructive) {
                                                appState.deleteProfile(profile)
                                                syncFieldsFromProfile()
                                            } label: {
                                                Label("移除此设备与凭据", systemImage: "trash")
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    Text("支持局域网 IP、域名及 Tailscale/WireGuard 远程访问")
                        .font(.caption)
                        .foregroundStyle(HDTheme.fgTertiary)
                        .multilineTextAlignment(.center)
                }
                .padding(.horizontal, 18)
                .padding(.bottom, 32)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .disabled(isLoading)
        .onDisappear { discovery.stop() }
        .onChange(of: serverURL) { _, _ in resetCredentials() }
        .onChange(of: username) { _, _ in resetCredentials() }
        .onAppear {
            syncFieldsFromProfile()
        }
    }

    private func fieldBlock<Content: View>(
        title: String,
        icon: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
                .font(.caption.weight(.semibold))
                .foregroundStyle(HDTheme.fgSecondary)
            HStack(spacing: 10) {
                Image(systemName: icon)
                    .font(.footnote)
                    .foregroundStyle(HDTheme.fgTertiary)
                    .frame(width: 18)
                content()
                    .foregroundStyle(HDTheme.fg)
            }
            .padding(.horizontal, 12)
            .frame(height: 46)
            .background(HDTheme.surfaceSecondary)
            .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
        }
    }

    private func syncFieldsFromProfile() {
        serverURL = appState.activeProfile.baseURL
        username = appState.activeProfile.username
        rememberPassword = appState.biometricEnabled && BiometricAuth.availableName != nil
        resetCredentials()
    }

    private func resetCredentials() {
        password = ""
        totpCode = ""
        showTotpField = false
        showPassword = false
        errorMessage = nil
    }

    private func submitLogin() async {
        isLoading = true
        errorMessage = nil
        defer { isLoading = false }
        let saveForBiometric = rememberPassword && BiometricAuth.availableName != nil
        if saveForBiometric && !appState.biometricEnabled {
            appState.biometricEnabled = true
        }
        do {
            try await appState.signIn(
                serverURL: serverURL,
                username: username.trimmingCharacters(in: .whitespaces),
                password: password,
                totpCode: showTotpField ? totpCode.trimmingCharacters(in: .whitespaces) : nil,
                rememberPassword: saveForBiometric
            )
        } catch HarborDeskAPIError.totpRequired(let msg) {
            showTotpField = true
            errorMessage = msg
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func biometricLogin() async {
        guard hasSavedPassword, !isLoading else { return }
        let profile = appState.activeProfile
        isLoading = true
        defer { isLoading = false }
        guard await BiometricAuth.authenticate(), hasSavedPassword, appState.activeProfile == profile else { return }
        if let savedPwd = KeychainStore.get(account: KeychainStore.passwordKey(for: appState.activeProfile.id)) {
            password = savedPwd
            await submitLogin()
            if !showTotpField { password = "" }
        }
    }
}
