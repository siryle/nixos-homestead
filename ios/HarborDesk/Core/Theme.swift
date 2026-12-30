import SwiftUI
import UIKit

enum HDTheme {
    // Adaptive fnOS × HarborDesk iOS surfaces
    static let canvas = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.071, green: 0.078, blue: 0.094, alpha: 1) // #121418
            : UIColor(red: 0.945, green: 0.957, blue: 0.976, alpha: 1) // #F1F4F9
    })

    static let canvasTopTint = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.094, green: 0.122, blue: 0.173, alpha: 1) // #181F2C
            : UIColor(red: 0.902, green: 0.933, blue: 0.980, alpha: 1) // #E6EEFA
    })

    static let card = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.114, green: 0.125, blue: 0.149, alpha: 1) // #1D2026
            : UIColor.white
    })

    static let surfaceSecondary = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.145, green: 0.161, blue: 0.196, alpha: 1) // #252932
            : UIColor(red: 0.933, green: 0.949, blue: 0.969, alpha: 1) // #EEF2F7
    })

    static let border = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.886, green: 0.910, blue: 0.941, alpha: 0.08)
            : UIColor(red: 0.059, green: 0.090, blue: 0.165, alpha: 0.075)
    })

    static let fg = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.929, green: 0.945, blue: 0.969, alpha: 1)
            : UIColor(red: 0.078, green: 0.110, blue: 0.169, alpha: 1)
    })

    static let fgSecondary = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.604, green: 0.643, blue: 0.710, alpha: 1)
            : UIColor(red: 0.322, green: 0.376, blue: 0.467, alpha: 1)
    })

    static let fgTertiary = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.424, green: 0.463, blue: 0.533, alpha: 1)
            : UIColor(red: 0.514, green: 0.569, blue: 0.655, alpha: 1)
    })

    static let accent = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.322, green: 0.580, blue: 1.0, alpha: 1) // #5294FF
            : UIColor(red: 0.145, green: 0.388, blue: 0.922, alpha: 1) // #2563EB
    })

    static let success = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.204, green: 0.827, blue: 0.600, alpha: 1) // #34D399
            : UIColor(red: 0.020, green: 0.588, blue: 0.412, alpha: 1) // #059669
    })

    static let warning = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.984, green: 0.749, blue: 0.141, alpha: 1) // #FBBF24
            : UIColor(red: 0.851, green: 0.467, blue: 0.024, alpha: 1) // #D97706
    })

    static let danger = Color(UIColor { tc in
        tc.userInterfaceStyle == .dark
            ? UIColor(red: 0.973, green: 0.443, blue: 0.443, alpha: 1) // #F87171
            : UIColor(red: 0.863, green: 0.149, blue: 0.149, alpha: 1) // #DC2626
    })

    static let purple = Color(red: 0.545, green: 0.361, blue: 0.965)
    static let cyan = Color(red: 0.024, green: 0.714, blue: 0.831)
}

enum AppAppearance: String, CaseIterable, Identifiable {
    case system
    case light
    case dark

    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: return "跟随系统"
        case .light: return "浅色模式"
        case .dark: return "深色模式"
        }
    }

    var colorScheme: ColorScheme? {
        switch self {
        case .system: return nil
        case .light: return .light
        case .dark: return .dark
        }
    }
}

struct HDPageBackground: View {
    var body: some View {
        LinearGradient(
            colors: [HDTheme.canvasTopTint, HDTheme.canvas, HDTheme.canvas],
            startPoint: .top,
            endPoint: .bottom
        )
        .ignoresSafeArea()
    }
}

struct HDCard<Content: View>: View {
    var padding: CGFloat = 14
    @ViewBuilder var content: () -> Content

    var body: some View {
        content()
            .padding(padding)
            .background(HDTheme.card)
            .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 18, style: .continuous)
                    .stroke(HDTheme.border, lineWidth: 1)
            )
            .shadow(color: Color.black.opacity(0.045), radius: 8, x: 0, y: 3)
    }
}

enum HDPillTone {
    case accent, success, warning, danger, neutral

    var foreground: Color {
        switch self {
        case .accent: return HDTheme.accent
        case .success: return HDTheme.success
        case .warning: return HDTheme.warning
        case .danger: return HDTheme.danger
        case .neutral: return HDTheme.fgSecondary
        }
    }

    var background: Color {
        switch self {
        case .accent: return HDTheme.accent.opacity(0.13)
        case .success: return HDTheme.success.opacity(0.14)
        case .warning: return HDTheme.warning.opacity(0.15)
        case .danger: return HDTheme.danger.opacity(0.13)
        case .neutral: return HDTheme.surfaceSecondary
        }
    }
}

struct HDStatusPill: View {
    let text: String
    var tone: HDPillTone = .neutral
    var dot: Bool = false

    var body: some View {
        HStack(spacing: 5) {
            if dot {
                Circle()
                    .fill(tone.foreground)
                    .frame(width: 6, height: 6)
            }
            Text(text)
                .font(.caption2.weight(.semibold))
        }
        .foregroundStyle(tone.foreground)
        .padding(.horizontal, 8)
        .padding(.vertical, 3.5)
        .background(tone.background)
        .clipShape(Capsule())
    }
}

struct HDSquircleIcon: View {
    let systemName: String
    let topColor: Color
    let bottomColor: Color
    var size: CGFloat = 48

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
                .fill(
                    LinearGradient(
                        colors: [topColor, bottomColor],
                        startPoint: .topLeading,
                        endPoint: .bottomTrailing
                    )
                )
                .overlay(
                    RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
                        .stroke(Color.white.opacity(0.28), lineWidth: 0.8)
                )
                .shadow(color: bottomColor.opacity(0.32), radius: 6, x: 0, y: 4)

            Image(systemName: systemName)
                .font(.system(size: size * 0.44, weight: .semibold))
                .foregroundStyle(.white)
        }
        .frame(width: size, height: size)
    }
}

struct HDRingGauge: View {
    let progress: Double // 0...1
    let tint: Color
    var size: CGFloat = 40
    var lineWidth: CGFloat = 4.2

    var body: some View {
        let clamped = min(max(progress, 0), 1)
        ZStack {
            Circle()
                .stroke(HDTheme.surfaceSecondary, lineWidth: lineWidth)
            Circle()
                .trim(from: 0, to: clamped)
                .stroke(tint, style: StrokeStyle(lineWidth: lineWidth, lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .frame(width: size, height: size)
    }
}

struct HDProgressBar: View {
    let progress: Double
    let colors: [Color]
    var height: CGFloat = 6

    var body: some View {
        let clamped = min(max(progress, 0), 1)
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(HDTheme.surfaceSecondary)
                Capsule()
                    .fill(
                        LinearGradient(
                            colors: colors,
                            startPoint: .leading,
                            endPoint: .trailing
                        )
                    )
                    .frame(width: max(clamped > 0 ? height : 0, geo.size.width * clamped))
            }
        }
        .frame(height: height)
    }
}
