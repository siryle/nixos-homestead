export function BrandLogo({ className = 'w-8 h-8 rounded-[10px]' }: { className?: string }) {
  return (
    <div
      className={`${className} shrink-0 overflow-hidden shadow-[0_6px_16px_-6px_rgba(37,99,235,0.6),inset_0_1px_0_rgba(255,255,255,0.35)]`}
      aria-hidden="true"
    >
      <svg viewBox="0 0 40 40" className="w-full h-full block" fill="none">
        <defs>
          <linearGradient id="hdLogoBg" x1="4" y1="2" x2="36" y2="38" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#38BDF8" />
            <stop offset="48%" stopColor="#2563EB" />
            <stop offset="100%" stopColor="#1E40AF" />
          </linearGradient>
          <linearGradient id="hdLogoGlow" x1="20" y1="0" x2="20" y2="24" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#FFFFFF" stopOpacity="0.34" />
            <stop offset="100%" stopColor="#FFFFFF" stopOpacity="0" />
          </linearGradient>
        </defs>
        <rect width="40" height="40" fill="url(#hdLogoBg)" />
        <rect width="40" height="22" fill="url(#hdLogoGlow)" />
        {/* Stylized geometric "H" harbor pillars + unifying bridge */}
        <rect x="9.5" y="10" width="5.5" height="16" rx="2.75" fill="#FFFFFF" />
        <rect x="25" y="10" width="5.5" height="16" rx="2.75" fill="#FFFFFF" fillOpacity="0.92" />
        <rect x="13" y="16" width="14" height="4.8" rx="2.4" fill="#FFFFFF" fillOpacity="0.88" />
        {/* Subtle harbor horizon wave */}
        <path
          d="M8.5 29.8C11.4 28.2 14.3 28.2 17.2 29.8C20.1 31.4 22.9 31.4 25.8 29.8C27.8 28.7 29.8 28.4 31.5 29.1"
          stroke="#FFFFFF"
          strokeWidth="2.4"
          strokeLinecap="round"
          strokeOpacity="0.85"
        />
      </svg>
    </div>
  );
}
