import SwiftUI
import UIKit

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
        .task(id: file.id) {
            guard file.hasThumb, let mid = file.mountId, uiImage == nil else { return }
            if let data = try? await api.fetchThumbnailData(mountId: mid, path: file.relPath),
               let img = UIImage(data: data) {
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
        case "mp4", "mov", "mkv", "avi", "webm":
            return (HDTheme.purple.opacity(0.14), HDTheme.purple)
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
