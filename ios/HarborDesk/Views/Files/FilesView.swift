import PhotosUI
import QuickLook
import SwiftUI
import UserNotifications
import UniformTypeIdentifiers

private struct PickedMedia: Transferable, Sendable {
    let url: URL
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .data) { received in
            let dest = FileManager.default.temporaryDirectory
                .appendingPathComponent(UUID().uuidString).appendingPathExtension(received.file.pathExtension)
            try FileManager.default.copyItem(at: received.file, to: dest)
            return PickedMedia(url: dest)
        }
    }
}

private enum UploadSource {
    case photo(PhotosPickerItem, String)
    case file(URL)
    var name: String {
        switch self {
        case .photo(_, let name): return name
        case .file(let url): return url.lastPathComponent
        }
    }
}

private enum FilesSectionMode: String, CaseIterable {
    case browse
    case starred
    case shares
    case trash
}

struct FilesView: View {
    @Environment(AppState.self) private var appState

    @State private var mobileSettings = false
    @State private var sectionMode: FilesSectionMode = .browse
    @State private var currentFolder: String = ""
    @State private var files: [FileItem] = []
    @State private var shares: [ShareItem] = []
    @State private var trash: [TrashItem] = []
    @State private var searchText: String = ""
    @State private var isGridView: Bool = false
    @State private var isLoading: Bool = false
    @State private var errorMessage: String?

    // Preview, Download & Sheets
    @State private var quickLookURL: URL?
    @State private var mediaStreamItem: MediaStreamItem?
    @State private var shareDownloadItem: ShareFileItem?
    @State private var textPreviewItem: TextPreviewItem?
    @State private var isDownloadingPreview: Bool = false
    @State private var previewActionTitle: String = "正在加载预览…"
    @State private var previewFileName: String = ""
    @State private var previewReceivedBytes: Int64 = 0
    @State private var previewTotalBytes: Int64 = 0
    @State private var previewTask: Task<Void, Never>?
    @State private var actionTarget: FileItem?
    @State private var pendingPermanentDelete: FileItem?
    @State private var pendingPurgeTrash: TrashItem?
    @State private var showRenameAlert: Bool = false
    @State private var renameDraft: String = ""
    @State private var showNewFolderAlert: Bool = false
    @State private var newFolderName: String = ""
    @State private var showShareSheet: Bool = false
    @State private var sharePassword: String = ""
    @State private var shareExpireHours: Int = 168
    @State private var createdShareURL: String?
    @State private var isCreatingShare: Bool = false
    @State private var currentFolderAccess: String?

    // Uploads (PhotosPicker + iOS Files importer)
    @State private var uploadTask: Task<Void, Never>?
    @State private var retryBatch: [UploadSource] = []
    @State private var retryDestination: (mount: String, folder: String, profile: String)?
    @State private var uploadErrors: [String] = []
    @State private var showPhotoPicker: Bool = false
    @State private var selectedPhotoItems: [PhotosPickerItem] = []
    @State private var showFileImporter: Bool = false
    @State private var uploadStatusText: String?
    @State private var uploadProgress: Double = 0

    private var activeMount: MountItem? {
        appState.mounts.first(where: { $0.id == appState.selectedMountId }) ?? appState.mounts.first
    }

    private var canWriteCurrentFolder: Bool {
        if let acc = currentFolderAccess, !acc.isEmpty {
            return acc == "rw" && activeMount?.kind != "115"
        }
        return activeMount?.isWritable == true
    }

    private func mountForItem(_ item: FileItem) -> MountItem? {
        if let mid = item.mountId, let found = appState.mounts.first(where: { $0.id == mid }) {
            return found
        }
        return activeMount
    }

    private var filteredFiles: [FileItem] {
        let q = searchText.trimmingCharacters(in: .whitespaces).lowercased()
        let base = q.isEmpty ? files : files.filter { $0.name.lowercased().contains(q) }
        return base.sorted { a, b in
            if a.isDir != b.isDir { return a.isDir }
            return a.name.localizedStandardCompare(b.name) == .orderedAscending
        }
    }

    private var pathSegments: [String] {
        currentFolder.split(separator: "/").map(String.init)
    }

    var body: some View {
        NavigationStack {
            ZStack(alignment: .bottomTrailing) {
                HDPageBackground()

                VStack(spacing: 0) {
                    topHeader
                    mountAndQuickChips
                    if sectionMode == .browse && !pathSegments.isEmpty {
                        breadcrumbBar
                    }
                    if let uploadStatusText {
                        uploadProgressBanner(uploadStatusText)
                    } else if let dest = retryDestination, !retryBatch.isEmpty, dest.profile == appState.activeProfile.id {
                        DisclosureGroup("未上传 \(retryBatch.count) 项") {
                            ForEach(uploadErrors.indices, id: \.self) { Text(uploadErrors[$0]).font(.caption) }
                            Button("重试未完成项") { startUpload(retryBatch, mount: dest.mount, folder: dest.folder) }
                            Button("清除本地列表") { retryBatch = []; uploadErrors = [] }
                        }.padding(.horizontal)
                    }

                    contentArea
                }

                // Floating "+" Action Menu in Browse Mode (anchored directly to "+" button)
                if sectionMode == .browse, canWriteCurrentFolder {
                    Menu {
                        Button {
                            showPhotoPicker = true
                        } label: {
                            Label("从相册上传照片 / 视频", systemImage: "photo.on.rectangle.angled")
                        }
                        Button {
                            showFileImporter = true
                        } label: {
                            Label("从「文件」App 上传", systemImage: "doc.badge.plus")
                        }
                        Divider()
                        Button {
                            newFolderName = ""
                            showNewFolderAlert = true
                        } label: {
                            Label("新建文件夹", systemImage: "folder.badge.plus")
                        }
                    } label: {
                        Image(systemName: "plus")
                            .font(.title3.weight(.bold))
                            .foregroundStyle(.white)
                            .frame(width: 52, height: 52)
                            .background(
                                LinearGradient(
                                    colors: [Color(red: 0.231, green: 0.510, blue: 0.965), HDTheme.accent],
                                    startPoint: .top,
                                    endPoint: .bottom
                                )
                            )
                            .clipShape(RoundedRectangle(cornerRadius: 17, style: .continuous))
                            .shadow(color: HDTheme.accent.opacity(0.45), radius: 10, x: 0, y: 6)
                    }
                    .padding(.trailing, 18)
                    .padding(.bottom, 18)
                    .accessibilityLabel("上传或新建")
                }

                if isDownloadingPreview {
                    ZStack {
                        Color.black.opacity(0.32).ignoresSafeArea()
                        VStack(spacing: 12) {
                            ProgressView()
                                .controlSize(.regular)
                            Text(previewFileName.isEmpty ? "正在加载预览…" : previewFileName)
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(HDTheme.fg)
                                .lineLimit(2)
                                .multilineTextAlignment(.center)

                            if previewTotalBytes > 0 {
                                ProgressView(value: min(1.0, Double(previewReceivedBytes) / Double(previewTotalBytes)))
                                    .tint(HDTheme.accent)
                                    .frame(width: 180)
                                Text("\(previewActionTitle) · \(HDFormat.bytes(previewReceivedBytes)) / \(HDFormat.bytes(previewTotalBytes))")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(HDTheme.fgSecondary)
                            } else {
                                Text(previewActionTitle)
                                    .font(.caption)
                                    .foregroundStyle(HDTheme.fgSecondary)
                            }

                            Button("取消", role: .cancel) {
                                cancelPreviewDownload()
                            }
                            .font(.footnote.weight(.semibold))
                            .padding(.horizontal, 18)
                            .padding(.vertical, 7)
                            .background(HDTheme.surfaceSecondary)
                            .foregroundStyle(HDTheme.fg)
                            .clipShape(Capsule())
                        }
                        .frame(width: 240)
                        .padding(20)
                        .background(.regularMaterial)
                        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
                        .shadow(color: .black.opacity(0.2), radius: 20, x: 0, y: 10)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            .toolbar(.hidden, for: .navigationBar)
            .task(id: "\(appState.selectedMountId ?? "")::\(sectionMode.rawValue)::\(currentFolder)") {
                await reloadCurrentView()
            }
            .quickLookPreview($quickLookURL)
            .fullScreenCover(item: $mediaStreamItem) { item in
                NativeMediaPlayerSheet(item: item)
            }
            .sheet(isPresented: $mobileSettings) {
                MobilePanel(canUpload: canWriteCurrentFolder && sectionMode == .browse && uploadTask == nil, destination: (activeMount?.name ?? "") + "/" + currentFolder) { urls in
                    mobileSettings = false
                    startUpload(urls.map(UploadSource.file), mount: activeMount?.id, folder: currentFolder)
                }
            }
            .sheet(item: $textPreviewItem) { item in
                TextPreviewSheet(item: item)
            }
            .sheet(item: $shareDownloadItem) { item in
                ActivityShareSheet(fileURL: item.url)
                    .presentationDetents([.medium, .large])
            }
            .photosPicker(
                isPresented: $showPhotoPicker,
                selection: $selectedPhotoItems,
                maxSelectionCount: 20,
                matching: .any(of: [.images, .videos]),
                photoLibrary: .shared()
            )
            .onChange(of: selectedPhotoItems) { _, items in
                guard !items.isEmpty else { return }
                let copy = items
                selectedPhotoItems = []
                if uploadTask != nil {
                    appState.showToast("当前已有上传任务进行中，请等待完成或取消后再试", isError: true)
                    return
                }
                let batch = UUID().uuidString.prefix(8)
                startUpload(copy.enumerated().map { idx, item in
                    let stableStem: String
                    if let assetId = item.itemIdentifier, !assetId.isEmpty {
                        let safe = assetId.replacingOccurrences(of: "[^A-Za-z0-9._-]", with: "_", options: .regularExpression)
                        stableStem = "IMG_\(safe.prefix(32))"
                    } else {
                        stableStem = "IMG_\(batch)_\(idx + 1)"
                    }
                    return .photo(item, stableStem)
                }, mount: activeMount?.id, folder: currentFolder)
            }
            .fileImporter(
                isPresented: $showFileImporter,
                allowedContentTypes: [.item],
                allowsMultipleSelection: true
            ) { result in
                switch result {
                case .success(let urls):
                    if uploadTask != nil {
                        appState.showToast("当前已有上传任务进行中，请等待完成或取消后再试", isError: true)
                        return
                    }
                    startUpload(urls.map(UploadSource.file), mount: activeMount?.id, folder: currentFolder)
                case .failure(let err):
                    appState.showToast("选择文件失败：\(err.localizedDescription)", isError: true)
                }
            }
            .onAppear { consumePendingNavigation() }
            .onChange(of: appState.pendingFileNavigation) { _, _ in
                consumePendingNavigation()
            }
            .onChange(of: appState.isAuthenticated) { _, authed in
                if !authed {
                    uploadTask?.cancel()
                    previewTask?.cancel()
                }
            }
            .alert("确认永久删除", isPresented: Binding(get: { pendingPermanentDelete != nil }, set: { if !$0 { pendingPermanentDelete = nil } })) {
                Button("取消", role: .cancel) { pendingPermanentDelete = nil }
                Button("永久删除", role: .destructive) {
                    if let target = pendingPermanentDelete {
                        pendingPermanentDelete = nil
                        Task { await deleteItem(target) }
                    }
                }
            } message: {
                Text("远程挂载不支持回收站，「\(pendingPermanentDelete?.name ?? "")」将被永久删除且无法恢复。")
            }
            .alert("确认彻底删除", isPresented: Binding(get: { pendingPurgeTrash != nil }, set: { if !$0 { pendingPurgeTrash = nil } })) {
                Button("取消", role: .cancel) { pendingPurgeTrash = nil }
                Button("彻底删除", role: .destructive) {
                    if let item = pendingPurgeTrash {
                        pendingPurgeTrash = nil
                        Task {
                            do {
                                try await appState.api.purgeTrashItem(id: item.id)
                                appState.showToast("已彻底删除「\(item.displayName)」")
                                await reloadCurrentView()
                            } catch {
                                appState.showToast(error.localizedDescription, isError: true)
                            }
                        }
                    }
                }
            } message: {
                Text("将从回收站永久删除「\(pendingPurgeTrash?.displayName ?? "")」，无法恢复。")
            }
            .alert("新建文件夹", isPresented: $showNewFolderAlert) {
                TextField("文件夹名称", text: $newFolderName)
                Button("取消", role: .cancel) {}
                Button("创建") { Task { await createNewFolder() } }
            }
            .alert("重命名", isPresented: $showRenameAlert) {
                TextField("新名称", text: $renameDraft)
                Button("取消", role: .cancel) { actionTarget = nil }
                Button("确定") { Task { await commitRename() } }
            }
            .sheet(isPresented: $showShareSheet, onDismiss: { actionTarget = nil }) {
                shareCreationSheet
                    .presentationDetents([.medium])
                    .presentationDragIndicator(.visible)
            }
        }
    }

    private var topHeader: some View {
        VStack(spacing: 10) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(headerTitle)
                        .font(.title2.weight(.bold))
                        .foregroundStyle(HDTheme.fg)
                    Text(headerSubtitle)
                        .font(.caption.monospaced())
                        .foregroundStyle(HDTheme.fgSecondary)
                        .lineLimit(1)
                }
                Spacer()
                Button { mobileSettings = true } label: {
                    Image(systemName: "iphone.and.arrow.forward")
                }.accessibilityLabel("移动端与离线收藏")
                if sectionMode == .browse || sectionMode == .starred {
                    Button {
                        isGridView.toggle()
                    } label: {
                        Image(systemName: isGridView ? "list.bullet" : "square.grid.2x2")
                            .font(.body.weight(.medium))
                            .foregroundStyle(HDTheme.fg)
                            .frame(width: 40, height: 40)
                            .background(HDTheme.card)
                            .clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous))
                            .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
                    }
                    .accessibilityLabel("切换列表或宫格视图")
                }
            }

            if sectionMode == .browse || sectionMode == .starred {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.footnote)
                        .foregroundStyle(HDTheme.fgTertiary)
                    TextField("过滤当前目录文件名…", text: $searchText)
                        .font(.subheadline)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if !searchText.isEmpty {
                        Button {
                            searchText = ""
                        } label: {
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
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 8)
    }

    private var headerTitle: String {
        switch sectionMode {
        case .browse: return "文件空间"
        case .starred: return "星标收藏"
        case .shares: return "外链分享"
        case .trash: return "回收站"
        }
    }

    private var headerSubtitle: String {
        switch sectionMode {
        case .browse:
            let base = activeMount?.name ?? "存储卷"
            return currentFolder.isEmpty ? "\(base) · \(filteredFiles.count) 项" : "/\(currentFolder) · \(filteredFiles.count) 项"
        case .starred: return "\(filteredFiles.count) 个收藏项"
        case .shares: return "\(shares.count) 个活跃分享"
        case .trash: return "\(trash.count) 个可还原项"
        }
    }

    private var mountAndQuickChips: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(appState.mounts) { m in
                    let active = sectionMode == .browse && appState.selectedMountId == m.id
                    chipButton(title: m.name, icon: m.kind == "115" ? "cloud.fill" : "internaldrive.fill", active: active) {
                        sectionMode = .browse
                        if appState.selectedMountId != m.id {
                            appState.selectedMountId = m.id
                            currentFolder = ""
                        }
                    }
                }
                chipButton(title: "星标", icon: "star.fill", active: sectionMode == .starred) {
                    sectionMode = .starred
                }
                chipButton(title: "外链", icon: "link", active: sectionMode == .shares) {
                    sectionMode = .shares
                }
                chipButton(title: "回收站", icon: "trash.fill", active: sectionMode == .trash) {
                    sectionMode = .trash
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 4)
        }
    }

    private func chipButton(title: String, icon: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Image(systemName: icon)
                    .font(.caption2)
                Text(title)
                    .font(.caption.weight(.semibold))
            }
            .padding(.horizontal, 12)
            .frame(height: 34)
            .background(active ? HDTheme.accent : HDTheme.card)
            .foregroundStyle(active ? .white : HDTheme.fgSecondary)
            .clipShape(Capsule())
            .overlay(Capsule().stroke(active ? Color.clear : HDTheme.border, lineWidth: 1))
        }
        .buttonStyle(.plain)
    }

    private var breadcrumbBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                Button {
                    currentFolder = ""
                } label: {
                    Text(activeMount?.name ?? "根目录")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(HDTheme.accent)
                }
                ForEach(Array(pathSegments.enumerated()), id: \.offset) { idx, seg in
                    Image(systemName: "chevron.right")
                        .font(.system(size: 9, weight: .bold))
                        .foregroundStyle(HDTheme.fgTertiary)
                    Button {
                        currentFolder = pathSegments.prefix(idx + 1).joined(separator: "/")
                    } label: {
                        Text(seg)
                            .font(.caption.weight(idx == pathSegments.count - 1 ? .bold : .medium))
                            .foregroundStyle(idx == pathSegments.count - 1 ? HDTheme.fg : HDTheme.accent)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 6)
        }
    }

    private func uploadProgressBanner(_ text: String) -> some View {
        HStack(spacing: 10) {
            ProgressView(value: uploadProgress)
                .tint(HDTheme.accent)
                .frame(width: 68)
            Text(text)
                .font(.caption.weight(.medium))
                .foregroundStyle(HDTheme.fg)
                .lineLimit(1)
            Spacer()
            Button("取消") { uploadTask?.cancel() }
            Text("\(Int((uploadProgress * 100).rounded()))%")
                .font(.caption2.monospaced().weight(.bold))
                .foregroundStyle(HDTheme.accent)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(HDTheme.accent.opacity(0.1))
    }

    @ViewBuilder
    private var contentArea: some View {
        if isLoading && files.isEmpty && shares.isEmpty && trash.isEmpty {
            VStack {
                Spacer()
                ProgressView("正在读取…")
                Spacer()
            }
        } else if let errorMessage {
            ContentUnavailableView(
                "加载失败",
                systemImage: "exclamationmark.triangle",
                description: Text(errorMessage)
            )
        } else {
            switch sectionMode {
            case .browse, .starred:
                fileBrowserContent
            case .shares:
                sharesListContent
            case .trash:
                trashListContent
            }
        }
    }

    private var fileBrowserContent: some View {
        ScrollView {
            if filteredFiles.isEmpty {
                ContentUnavailableView(
                    sectionMode == .starred ? "暂无星标文件" : "目录为空",
                    systemImage: sectionMode == .starred ? "star" : "folder",
                    description: Text(sectionMode == .starred ? "在文件操作菜单中可收藏常用目录或文件" : "点击右下角 + 可从相册或文件 App 上传")
                )
                .padding(.top, 50)
            } else if isGridView {
                let cols = Array(repeating: GridItem(.flexible(), spacing: 10), count: 3)
                LazyVGrid(columns: cols, spacing: 10) {
                    ForEach(filteredFiles) { file in
                        Button {
                            handleFileTap(file)
                        } label: {
                            VStack(spacing: 8) {
                                FileThumbnailView(file: file, api: appState.api)
                                Text(file.name)
                                    .font(.caption.weight(.medium))
                                    .foregroundStyle(HDTheme.fg)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.center)
                            }
                            .frame(maxWidth: .infinity, minHeight: 96)
                            .padding(10)
                            .background(HDTheme.card)
                            .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                            .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).stroke(HDTheme.border, lineWidth: 1))
                        }
                        .buttonStyle(.plain)
                        .contextMenu {
                            fileActionMenuItems(for: file)
                        }
                    }
                }
                .padding(16)
            } else {
                HDCard(padding: 0) {
                    LazyVStack(spacing: 0) {
                        ForEach(Array(filteredFiles.enumerated()), id: \.element.id) { idx, file in
                            HStack(spacing: 12) {
                                FileThumbnailView(file: file, api: appState.api)

                                VStack(alignment: .leading, spacing: 3) {
                                    HStack(spacing: 5) {
                                        Text(file.name)
                                            .font(.subheadline.weight(.semibold))
                                            .foregroundStyle(HDTheme.fg)
                                            .lineLimit(1)
                                        if file.starred {
                                            Image(systemName: "star.fill")
                                                .font(.system(size: 10))
                                                .foregroundStyle(HDTheme.warning)
                                        }
                                    }
                                    Text(fileMetaLine(file))
                                        .font(.caption.monospaced())
                                        .foregroundStyle(HDTheme.fgTertiary)
                                        .lineLimit(1)
                                }

                                Spacer(minLength: 4)

                                Menu {
                                    fileActionMenuItems(for: file)
                                } label: {
                                    Image(systemName: "ellipsis")
                                        .font(.body)
                                        .foregroundStyle(HDTheme.fgSecondary)
                                        .frame(width: 40, height: 44)
                                        .contentShape(Rectangle())
                                }
                                .accessibilityLabel("文件操作")
                            }
                            .padding(.leading, 14)
                            .padding(.trailing, 6)
                            .frame(minHeight: 60)
                            .contentShape(Rectangle())
                            .onTapGesture {
                                handleFileTap(file)
                            }

                            if idx < filteredFiles.count - 1 {
                                Divider().padding(.leading, 66)
                            }
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                .padding(.bottom, 84)
            }
        }
        .refreshable {
            await reloadCurrentView()
        }
    }

    private var sharesListContent: some View {
        ScrollView {
            if shares.isEmpty {
                ContentUnavailableView("暂无外链分享", systemImage: "link", description: Text("在任意文件操作菜单中可生成提取码外链"))
                    .padding(.top, 50)
            } else {
                VStack(spacing: 10) {
                    ForEach(shares) { share in
                        HDCard {
                            HStack {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(share.displayName)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundStyle(HDTheme.fg)
                                        .lineLimit(1)
                                    Text("\(share.hasPassword == true ? "提取码保护" : "公开") · 浏览 \(share.views ?? 0) · 下载 \(share.downloads ?? 0)")
                                        .font(.caption)
                                        .foregroundStyle(HDTheme.fgSecondary)
                                }
                                Spacer()
                                HStack(spacing: 8) {
                                    if let link = appState.api.shareLink(share) {
                                        Button {
                                            UIPasteboard.general.string = link
                                            appState.showToast("已复制分享链接")
                                        } label: {
                                            Image(systemName: "doc.on.doc")
                                                .frame(width: 36, height: 36)
                                                .background(HDTheme.surfaceSecondary)
                                                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                        }
                                    }
                                    Button(role: .destructive) {
                                        Task {
                                            do {
                                                try await appState.api.deleteShare(id: share.id)
                                                appState.showToast("已取消外链分享")
                                                await reloadCurrentView()
                                            } catch { appState.showToast(error.localizedDescription, isError: true) }
                                        }
                                    } label: {
                                        Image(systemName: "trash")
                                            .foregroundStyle(HDTheme.danger)
                                            .frame(width: 36, height: 36)
                                            .background(HDTheme.danger.opacity(0.1))
                                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                    }
                                }
                            }
                        }
                    }
                }
                .padding(16)
            }
        }
        .refreshable { await reloadCurrentView() }
    }

    private var trashListContent: some View {
        ScrollView {
            if trash.isEmpty {
                ContentUnavailableView("回收站为空", systemImage: "trash", description: Text("删除的本地文件会先进入安全回收站"))
                    .padding(.top, 50)
            } else {
                VStack(spacing: 10) {
                    ForEach(trash) { item in
                        HDCard {
                            HStack {
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(item.displayName)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundStyle(HDTheme.fg)
                                        .lineLimit(1)
                                    Text("\(item.mountName ?? "") · \(HDFormat.bytes(item.size, zero: "—")) · \(HDFormat.shortTimestamp(item.deletedAt))")
                                        .font(.caption.monospaced())
                                        .foregroundStyle(HDTheme.fgTertiary)
                                }
                                Spacer()
                                HStack(spacing: 8) {
                                    Button("还原") {
                                        Task {
                                            do {
                                                try await appState.api.restoreTrashItem(id: item.id)
                                                appState.showToast("已还原「\(item.displayName)」")
                                                await reloadCurrentView()
                                            } catch { appState.showToast(error.localizedDescription, isError: true) }
                                        }
                                    }
                                    .font(.caption.weight(.semibold))
                                    .padding(.horizontal, 12)
                                    .frame(height: 34)
                                    .background(HDTheme.accent.opacity(0.13))
                                    .foregroundStyle(HDTheme.accent)
                                    .clipShape(Capsule())

                                    Button(role: .destructive) {
                                        pendingPurgeTrash = item
                                    } label: {
                                        Image(systemName: "trash")
                                            .foregroundStyle(HDTheme.danger)
                                            .frame(width: 34, height: 34)
                                            .background(HDTheme.danger.opacity(0.1))
                                            .clipShape(Circle())
                                    }
                                }
                            }
                        }
                    }
                }
                .padding(16)
            }
        }
        .refreshable { await reloadCurrentView() }
    }

    private var shareCreationSheet: some View {
        NavigationStack {
            Form {
                if let item = actionTarget {
                    Section("分享文件") {
                        Text(item.name).font(.subheadline.weight(.semibold))
                    }
                }
                Section("分享设置") {
                    TextField("可选提取码（留空为公开）", text: $sharePassword)
                        .textInputAutocapitalization(.never)
                    Picker("有效期", selection: $shareExpireHours) {
                        Text("24 小时").tag(24)
                        Text("7 天").tag(168)
                        Text("30 天").tag(720)
                        Text("永久有效").tag(0)
                    }
                }
                if let url = createdShareURL {
                    Section("已生成外链") {
                        Text(url)
                            .font(.footnote.monospaced())
                            .textSelection(.enabled)
                        Button("复制链接") {
                            UIPasteboard.general.string = url
                            appState.showToast("已复制外链地址")
                        }
                    }
                }
            }
            .navigationTitle("创建外链分享")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { showShareSheet = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(isCreatingShare ? "生成中…" : "生成") {
                        Task { await createShareLink() }
                    }
                    .disabled(isCreatingShare)
                }
            }
        }
    }

    // MARK: - Actions

    private func fileMetaLine(_ file: FileItem) -> String {
        let sizeText = file.isDir ? "文件夹" : HDFormat.bytes(file.size)
        let timeText = HDFormat.shortTimestamp(file.modTime)
        return "\(sizeText) · \(timeText)"
    }

    private func consumePendingNavigation() {
        guard let nav = appState.pendingFileNavigation else { return }
        appState.pendingFileNavigation = nil
        sectionMode = .browse
        appState.selectedMountId = nav.mountId
        currentFolder = nav.folder
        if let rel = nav.highlightRelPath, !rel.isEmpty {
            let fileName = (rel as NSString).lastPathComponent
            if !fileName.isEmpty {
                searchText = fileName
            }
        }
    }

    private func handleFileTap(_ file: FileItem) {
        if file.isDir {
            sectionMode = .browse
            if let mid = file.mountId { appState.selectedMountId = mid }
            currentFolder = file.relPath
        } else {
            startPreview(file)
        }
    }

    private func reloadCurrentView() async {
        isLoading = true
        errorMessage = nil
        defer { isLoading = false }
        do {
            switch sectionMode {
            case .browse:
                if appState.mounts.isEmpty {
                    let ms = try await appState.api.fetchMounts()
                    appState.mounts = ms
                    if appState.selectedMountId == nil { appState.selectedMountId = ms.first?.id }
                }
                guard let mid = activeMount?.id else {
                    files = []
                    currentFolderAccess = nil
                    return
                }
                let result = try await appState.api.fetchFiles(mountId: mid, path: currentFolder)
                files = result.items
                currentFolderAccess = result.access
            case .starred:
                currentFolderAccess = nil
                files = try await appState.api.fetchFavorites()
            case .shares:
                currentFolderAccess = nil
                shares = try await appState.api.fetchShares()
            case .trash:
                currentFolderAccess = nil
                trash = try await appState.api.fetchTrash()
            }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private static let textPreviewExtensions: Set<String> = [
        "txt", "md", "markdown", "json", "yml", "yaml", "nix", "sh", "bash", "zsh",
        "log", "conf", "cfg", "ini", "toml", "csv", "tsv", "env", "xml", "sql",
        "go", "rs", "py", "js", "ts", "tsx", "jsx", "swift", "c", "h", "cpp", "java", "css", "html"
    ]

    private static let streamVideoExtensions: Set<String> = [
        "mp4", "m4v", "mov", "mkv", "avi", "flv", "webm", "wmv", "rmvb", "rm", "vob", "mpg", "mpeg", "m2ts", "ts", "asf"
    ]

    private static let streamAudioExtensions: Set<String> = [
        "mp3", "m4a", "aac", "flac", "wav", "ogg", "opus", "ape", "wma", "aiff"
    ]

    private func cancelPreviewDownload() {
        previewTask?.cancel()
        previewTask = nil
        isDownloadingPreview = false
        previewFileName = ""
        previewReceivedBytes = 0
        previewTotalBytes = 0
    }

    private func startPreview(_ file: FileItem) {
        guard !isDownloadingPreview else { return }
        if let mid = file.mountId ?? activeMount?.id {
            let ext = file.fileExtension
            if Self.streamVideoExtensions.contains(ext) {
                if let stream = try? appState.api.mediaStreamRequest(mountId: mid, relPath: file.relPath, kind: "video") {
                    mediaStreamItem = MediaStreamItem(title: file.name, url: stream.url, headers: stream.headers, isAudio: false)
                    return
                }
            } else if Self.streamAudioExtensions.contains(ext) {
                if let stream = try? appState.api.mediaStreamRequest(mountId: mid, relPath: file.relPath, kind: "audio") {
                    mediaStreamItem = MediaStreamItem(title: file.name, url: stream.url, headers: stream.headers, isAudio: true)
                    return
                }
            }
        }
        previewTask?.cancel()
        previewTask = Task {
            await openQuickLook(file)
        }
    }

    @ViewBuilder
    private func fileActionMenuItems(for item: FileItem) -> some View {
        if !item.isDir {
            Button {
                guard let mount = mountForItem(item)?.id else { return }
                Task {
                    do {
                        try await MobileTools.keep(item, mount: mount, app: appState)
                        appState.showToast("已保存到系统文件，可在离线收藏中管理")
                    } catch { appState.showToast(error.localizedDescription, isError: true) }
                }
            } label: { Label("离线收藏到系统文件", systemImage: "icloud.and.arrow.down") }
            Button {
                startPreview(item)
            } label: {
                Label("预览 / 打开", systemImage: "eye")
            }
            Button {
                startDownload(item)
            } label: {
                Label("下载 / 保存", systemImage: "arrow.down.circle")
            }
        }
        Button {
            Task { await toggleStar(item) }
        } label: {
            Label(item.starred ? "取消星标" : "收藏星标", systemImage: item.starred ? "star.slash" : "star")
        }
        Button {
            actionTarget = item
            sharePassword = ""
            createdShareURL = nil
            showShareSheet = true
        } label: {
            Label("创建外链分享", systemImage: "link")
        }
        let itemMount = mountForItem(item)
        let isRemoteMount = itemMount?.kind == "smb" || itemMount?.kind == "115"
        let writable = sectionMode == .browse ? canWriteCurrentFolder : (itemMount?.isWritable == true)
        if writable {
            Divider()
            Button {
                actionTarget = item
                renameDraft = item.name
                showRenameAlert = true
            } label: {
                Label("重命名", systemImage: "pencil")
            }
            Button(role: .destructive) {
                if isRemoteMount {
                    pendingPermanentDelete = item
                } else {
                    Task { await deleteItem(item) }
                }
            } label: {
                Label(isRemoteMount ? "永久删除" : "移至回收站", systemImage: "trash")
            }
        }
    }

    private func startDownload(_ file: FileItem) {
        guard !isDownloadingPreview else { return }
        previewTask?.cancel()
        previewTask = Task {
            await downloadForSave(file)
        }
    }

    private func downloadForSave(_ file: FileItem) async {
        guard let mid = file.mountId ?? activeMount?.id else { return }
        isDownloadingPreview = true
        previewActionTitle = "正在下载"
        previewFileName = file.name
        previewReceivedBytes = 0
        previewTotalBytes = file.size
        defer {
            isDownloadingPreview = false
            previewTask = nil
        }

        do {
            let cacheKey = file.modTime.flatMap { $0.isEmpty ? nil : "\(appState.activeProfile.id)::\(mid)::\(file.relPath)::\(file.size)::\($0)" } ?? ""
            let localURL = try await appState.api.downloadFileForPreview(
                mountId: mid,
                relPath: file.relPath,
                fileName: file.name,
                sizeHint: file.size,
                cacheKey: cacheKey,
                download: true
            ) { done, total in
                previewReceivedBytes = done
                if total > 0 { previewTotalBytes = total }
            }
            try Task.checkCancellation()
            shareDownloadItem = ShareFileItem(url: localURL)
        } catch is CancellationError {
            // User cancelled download
        } catch {
            appState.showToast("下载失败：\(error.localizedDescription)", isError: true)
        }
    }

    private func openQuickLook(_ file: FileItem) async {
        guard let mid = file.mountId ?? activeMount?.id else { return }
        isDownloadingPreview = true
        previewActionTitle = "正在加载预览"
        previewFileName = file.name
        previewReceivedBytes = 0
        previewTotalBytes = file.size
        defer {
            isDownloadingPreview = false
            previewTask = nil
        }

        do {
            // Fast path: text/code files <= 2 MiB use HarborDesk /api/files/content (auto GBK/UTF-8 decoding)
            if Self.textPreviewExtensions.contains(file.fileExtension) && file.size <= 2 * 1024 * 1024 {
                let res = try await appState.api.fetchTextContent(mountId: mid, relPath: file.relPath)
                try Task.checkCancellation()
                textPreviewItem = TextPreviewItem(
                    title: file.name,
                    content: res.content,
                    encodingLabel: res.encodingLabel
                )
                return
            }

            let cacheKey = file.modTime.flatMap { $0.isEmpty ? nil : "\(appState.activeProfile.id)::\(mid)::\(file.relPath)::\(file.size)::\($0)" } ?? ""
            let localURL = try await appState.api.downloadFileForPreview(
                mountId: mid,
                relPath: file.relPath,
                fileName: file.name,
                sizeHint: file.size,
                cacheKey: cacheKey
            ) { done, total in
                previewReceivedBytes = done
                if total > 0 { previewTotalBytes = total }
            }
            try Task.checkCancellation()
            quickLookURL = localURL
        } catch is CancellationError {
            // User cancelled preview cleanly
        } catch {
            appState.showToast("加载预览失败：\(error.localizedDescription)", isError: true)
        }
    }

    private func toggleStar(_ file: FileItem) async {
        guard let mid = file.mountId ?? activeMount?.id else { return }
        do {
            try await appState.api.toggleFavorite(mountId: mid, path: file.relPath)
            appState.showToast(file.starred ? "已取消星标" : "已添加星标")
            await reloadCurrentView()
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func createNewFolder() async {
        let name = newFolderName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, let mid = activeMount?.id else { return }
        do {
            try await appState.api.createFolder(mountId: mid, folder: currentFolder, name: name)
            appState.showToast("已创建文件夹「\(name)」")
            await reloadCurrentView()
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func commitRename() async {
        guard let item = actionTarget, let mid = item.mountId ?? activeMount?.id else { return }
        let name = renameDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        defer { actionTarget = nil }
        do {
            try await appState.api.renameFile(mountId: mid, path: item.relPath, newName: name)
            appState.showToast("已重命名为「\(name)」")
            await reloadCurrentView()
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func deleteItem(_ item: FileItem) async {
        let targetMount = mountForItem(item)
        guard let mid = item.mountId ?? targetMount?.id else { return }
        let permanent = targetMount?.kind == "smb" || targetMount?.kind == "115"
        do {
            try await appState.api.deleteFile(mountId: mid, path: item.relPath, permanent: permanent)
            appState.showToast(permanent ? "已永久删除「\(item.name)」" : "已将「\(item.name)」移至回收站")
            await reloadCurrentView()
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func createShareLink() async {
        guard !isCreatingShare, let item = actionTarget, let mid = item.mountId ?? activeMount?.id else { return }
        isCreatingShare = true
        defer { isCreatingShare = false }
        do {
            let link = try await appState.api.createShare(
                mountId: mid,
                path: item.relPath,
                password: sharePassword.trimmingCharacters(in: .whitespaces),
                expireHours: shareExpireHours
            )
            createdShareURL = link
            UIPasteboard.general.string = link
            appState.showToast("已生成外链并复制到剪贴板")
        } catch {
            appState.showToast(error.localizedDescription, isError: true)
        }
    }

    private func startUpload(_ items: [UploadSource], mount: String?, folder: String) {
        guard let mount, uploadTask == nil, !items.isEmpty else { return }
        let api = appState.api
        let profile = appState.activeProfile.id
        retryDestination = (mount, folder, profile)
        retryBatch = []
        uploadErrors = []
        uploadProgress = 0
        uploadStatusText = "正在准备上传…"
        uploadTask = Task { @MainActor in
            let live = UploadLive(count: items.count)
            defer { live.finish(); uploadStatusText = nil; uploadTask = nil }
            var succeeded = 0
            var failures: [UploadSource] = []
            for (idx, item) in items.enumerated() {
                guard !Task.isCancelled, appState.api === api else {
                    failures.append(contentsOf: items.dropFirst(idx))
                    break
                }
                uploadStatusText = "\(idx + 1)/\(items.count) · \(item.name)"
                do {
                    let url: URL
                    let filename: String
                    let temporary: Bool
                    switch item {
                    case .photo(let picker, let name):
                        guard let picked = try await picker.loadTransferable(type: PickedMedia.self) else { throw URLError(.cannotDecodeContentData) }
                        url = picked.url
                        let ext = url.pathExtension.isEmpty ? (picker.supportedContentTypes.first?.preferredFilenameExtension ?? "bin") : url.pathExtension
                        filename = name + "." + ext
                        temporary = true
                    case .file(let selected):
                        url = selected
                        filename = item.name
                        temporary = false
                    }
                    let scoped = !temporary && url.startAccessingSecurityScopedResource()
                    defer {
                        if temporary { try? FileManager.default.removeItem(at: url) }
                        if scoped { url.stopAccessingSecurityScopedResource() }
                    }
                    let count = items.count
                    try await api.uploadFile(mountId: mount, folder: folder, fileName: filename, fileURL: url, profileID: profile) { progress in
                        uploadProgress = (Double(idx) + progress) / Double(count)
                        live.progress(uploadProgress)
                    }
                    if let inbox = SharedNAS.inbox, url.deletingLastPathComponent().deletingLastPathComponent().standardizedFileURL.path == inbox.standardizedFileURL.path {
                        try? FileManager.default.removeItem(at: url)
                    }
                    succeeded += 1
                } catch {
                    failures.append(item)
                    if error is CancellationError { continue }
                    uploadErrors.append("\(item.name) · \(error.localizedDescription)")
                }
            }
            retryBatch = failures
            guard appState.api === api else { return }
            let skipped = items.count - succeeded - uploadErrors.count
            appState.showToast("上传成功 \(succeeded) 项，失败 \(uploadErrors.count) 项，跳过 \(skipped) 项", isError: !failures.isEmpty)
            await reloadCurrentView()
        }
    }
}
