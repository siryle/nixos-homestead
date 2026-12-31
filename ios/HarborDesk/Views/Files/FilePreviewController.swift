import AVFoundation
import AVKit
import SwiftUI
import UIKit

final class ThumbnailCache: @unchecked Sendable {
    static let shared = ThumbnailCache()
    private let cache: NSCache<NSString, UIImage> = {
        let c = NSCache<NSString, UIImage>()
        c.countLimit = 250
        c.totalCostLimit = 48 * 1024 * 1024
        return c
    }()

    func image(for key: String) -> UIImage? {
        cache.object(forKey: key as NSString)
    }

    func set(_ image: UIImage, for key: String) {
        let cost = Int(image.size.width * image.size.height * image.scale * image.scale * 4)
        cache.setObject(image, forKey: key as NSString, cost: max(1, cost))
    }

    func clear() {
        cache.removeAllObjects()
    }
}

struct MediaStreamItem: Identifiable {
    let id = UUID()
    let title: String
    let url: URL
    let headers: [String: String]
    let isAudio: Bool
}

struct NativeMediaPlayerSheet: View {
    @Environment(\.dismiss) private var dismiss
    let item: MediaStreamItem
    @State private var player: AVPlayer?

    var body: some View {
        NavigationStack {
            ZStack {
                Color.black.ignoresSafeArea()
                if let player {
                    VideoPlayer(player: player)
                        .ignoresSafeArea(edges: .bottom)
                } else {
                    ProgressView("正在准备流媒体…")
                        .tint(.white)
                        .foregroundStyle(.white)
                }
            }
            .navigationTitle(item.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .onAppear {
                let options: [String: Any] = item.headers.isEmpty
                    ? [:]
                    : ["AVURLAssetHTTPHeaderFieldsKey": item.headers]
                let asset = AVURLAsset(url: item.url, options: options)
                let avPlayer = AVPlayer(playerItem: AVPlayerItem(asset: asset))
                self.player = avPlayer
                avPlayer.play()
            }
            .onDisappear {
                player?.pause()
                player = nil
            }
        }
    }
}

struct ShareFileItem: Identifiable {
    let id = UUID()
    let url: URL
}

struct ActivityShareSheet: UIViewControllerRepresentable {
    let fileURL: URL

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: [fileURL], applicationActivities: nil)
    }

    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}

struct TextPreviewItem: Identifiable {
    let id = UUID()
    let title: String
    let content: String
    let encodingLabel: String?
}

struct TextPreviewSheet: View {
    @Environment(\.dismiss) private var dismiss
    let item: TextPreviewItem

    @State private var copied: Bool = false

    var body: some View {
        NavigationStack {
            ScrollView {
                Text(item.content.isEmpty ? "（空文件）" : item.content)
                    .font(.system(size: 13.5, design: .monospaced))
                    .foregroundStyle(HDTheme.fg)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
                    .textSelection(.enabled)
            }
            .background(HDTheme.canvas)
            .navigationTitle(item.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    if let enc = item.encodingLabel, !enc.isEmpty {
                        Text(enc)
                            .font(.caption2.monospaced())
                            .foregroundStyle(HDTheme.fgTertiary)
                    }
                    Button {
                        UIPasteboard.general.string = item.content
                        copied = true
                    } label: {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                    }
                    .accessibilityLabel("复制文本")
                }
            }
        }
    }
}

struct FileThumbnailView: View {
    let file: FileItem
    let api: HarborDeskAPI

    @State private var uiImage: UIImage?

    var body: some View {
        Group {
            if let uiImage {
                Image(uiImage: uiImage)
                    .resizable()
                    .scaledToFill()
                    .frame(width: 40, height: 40)
                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            } else {
                fileBadge
            }
        }
        .task(id: "\(file.id)|\(file.modTime ?? "")") {
            guard file.hasThumb, let mid = file.mountId else { return }
            let cacheKey = "\(api.baseURL.absoluteString)|\(mid)|\(file.relPath)|\(file.modTime ?? "")"
            if let cached = ThumbnailCache.shared.image(for: cacheKey) {
                uiImage = cached
                return
            }
            if let data = try? await api.fetchThumbnailData(mountId: mid, path: file.relPath),
               let img = UIImage(data: data) {
                ThumbnailCache.shared.set(img, for: cacheKey)
                uiImage = img
            }
        }
    }

    private var badgeStyle: (Color, Color) {
        if file.isDir {
            return (HDTheme.accent.opacity(0.14), HDTheme.accent)
        }
        switch file.fileExtension {
        case "jpg", "jpeg", "png", "heic", "webp", "gif":
            return (Color.pink.opacity(0.14), Color.pink)
        case "mp4", "mov", "mkv", "avi", "webm", "flv", "m4v", "ts":
            return (HDTheme.purple.opacity(0.14), HDTheme.purple)
        case "mp3", "flac", "wav", "m4a", "aac", "ogg", "opus", "ape", "cue":
            return (Color.mint.opacity(0.16), Color.teal)
        case "xlsx", "csv":
            return (HDTheme.success.opacity(0.14), HDTheme.success)
        case "docx", "doc", "md", "txt":
            return (HDTheme.accent.opacity(0.14), HDTheme.accent)
        case "pptx", "ppt":
            return (Color.orange.opacity(0.15), Color.orange)
        case "pdf":
            return (HDTheme.danger.opacity(0.13), HDTheme.danger)
        case "yml", "yaml", "json", "nix", "sh", "go", "ts", "swift":
            return (HDTheme.warning.opacity(0.15), HDTheme.warning)
        case "zip", "tar", "gz", "tgz", "7z":
            return (Color.indigo.opacity(0.14), Color.indigo)
        default:
            return (HDTheme.surfaceSecondary, HDTheme.fgSecondary)
        }
    }

    private var fileBadge: some View {
        let (bg, fg) = badgeStyle
        return ZStack {
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(bg)
            if file.isDir {
                Image(systemName: "folder.fill")
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(fg)
            } else {
                Text(file.badgeText)
                    .font(.system(size: 10, weight: .bold, design: .monospaced))
                    .foregroundStyle(fg)
            }
        }
        .frame(width: 40, height: 40)
    }
}
