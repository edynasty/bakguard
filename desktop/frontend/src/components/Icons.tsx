import type { SVGProps } from 'react';

type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function Base({ size = 16, children, ...rest }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...rest}
    >
      {children}
    </svg>
  );
}

export function ShieldCheckIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 3l7 3v5.5c0 4.7-3 8.2-7 9.5-4-1.3-7-4.8-7-9.5V6l7-3z" />
      <path d="M9 12.2l2.1 2.1 4.1-4.3" />
    </Base>
  );
}

export function OverviewIcon(p: IconProps) {
  return (
    <Base {...p}>
      <rect x="3.5" y="3.5" width="7" height="7" rx="1.8" />
      <rect x="13.5" y="3.5" width="7" height="7" rx="1.8" />
      <rect x="3.5" y="13.5" width="7" height="7" rx="1.8" />
      <rect x="13.5" y="13.5" width="7" height="7" rx="1.8" />
    </Base>
  );
}

export function ClockLayersIcon(p: IconProps) {
  return (
    <Base {...p}>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </Base>
  );
}

export function ScanBroomIcon(p: IconProps) {
  return (
    <Base {...p}>
      <circle cx="11" cy="11" r="6.5" />
      <path d="M20 20l-4.2-4.2" />
      <path d="M8.5 11h5" />
      <path d="M11 8.5v5" />
    </Base>
  );
}

export function PlugIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 22v-5" />
      <path d="M9 8V3" />
      <path d="M15 8V3" />
      <path d="M18 8v5a6 6 0 0 1-12 0V8h12z" />
    </Base>
  );
}

export function SettingsIcon(p: IconProps) {
  return (
    <Base {...p}>
      <circle cx="12" cy="12" r="3.2" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
    </Base>
  );
}

export function SearchIcon(p: IconProps) {
  return (
    <Base {...p}>
      <circle cx="11" cy="11" r="7" />
      <path d="M20 20l-3.8-3.8" />
    </Base>
  );
}

export function PlusIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 5v14" />
      <path d="M5 12h14" />
    </Base>
  );
}

export function RefreshIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M20 11a8 8 0 1 0 2 5.3" />
      <path d="M20 4v7h-7" />
    </Base>
  );
}

export function FileIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8l-5-5z" />
      <path d="M14 3v5h5" />
    </Base>
  );
}

export function FolderIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M3 7a2 2 0 0 1 2-2h4.2l2 2H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z" />
    </Base>
  );
}

export function ServerIcon(p: IconProps) {
  return (
    <Base {...p}>
      <rect x="3" y="4" width="18" height="6" rx="1.5" />
      <rect x="3" y="14" width="18" height="6" rx="1.5" />
      <circle cx="7" cy="7" r="0.8" fill="currentColor" />
      <circle cx="7" cy="17" r="0.8" fill="currentColor" />
    </Base>
  );
}

export function CloudIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M6.5 19h11a4 4 0 0 0 .8-7.9A5.5 5.5 0 0 0 7.7 9.4 4.2 4.2 0 0 0 6.5 19z" />
    </Base>
  );
}

export function HardDriveIcon(p: IconProps) {
  return (
    <Base {...p}>
      <rect x="3" y="6" width="18" height="12" rx="2" />
      <path d="M3 13h18" />
      <circle cx="17" cy="15.5" r="0.7" fill="currentColor" />
    </Base>
  );
}

export function LockIcon(p: IconProps) {
  return (
    <Base {...p}>
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 8 0v4" />
    </Base>
  );
}

export function UploadCloudIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 16V8" />
      <path d="M8.5 11.5L12 8l3.5 3.5" />
      <path d="M20 16.5a4 4 0 0 0-1.2-7.8 5.5 5.5 0 0 0-10.6-1.4A4.2 4.2 0 0 0 4 15.5" />
    </Base>
  );
}

export function DownloadCloudIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 10v8" />
      <path d="M8.5 14.5L12 18l3.5-3.5" />
      <path d="M20 15.5a4 4 0 0 0-1.2-7.8 5.5 5.5 0 0 0-10.6-1.4A4.2 4.2 0 0 0 4 14.5" />
    </Base>
  );
}

export function RestoreIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
      <path d="M3 3v5h5" />
    </Base>
  );
}

export function TrashIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M4 7h16" />
      <path d="M10 11v6" />
      <path d="M14 11v6" />
      <path d="M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12" />
      <path d="M9 7V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v3" />
    </Base>
  );
}

export function CopyIcon(p: IconProps) {
  return (
    <Base {...p}>
      <rect x="9" y="9" width="11" height="11" rx="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </Base>
  );
}

export function ExternalLinkIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M14 4h6v6" />
      <path d="M10 14L20 4" />
      <path d="M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" />
    </Base>
  );
}

export function CloseIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M18 6L6 18" />
      <path d="M6 6l12 12" />
    </Base>
  );
}

export function CheckCircleIcon(p: IconProps) {
  return (
    <Base {...p}>
      <circle cx="12" cy="12" r="9" />
      <path d="M8.5 12.2l2.3 2.3 4.7-4.8" />
    </Base>
  );
}

export function ArrowsExchangeIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M7 16l-4-4 4-4" />
      <path d="M3 12h18" />
      <path d="M17 8l4 4-4 4" />
    </Base>
  );
}

export function AlertIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 3L2.8 19.2a1 1 0 0 0 .9 1.5h16.6a1 1 0 0 0 .9-1.5L12 3z" />
      <path d="M12 9.5v4.5" />
      <circle cx="12" cy="17" r="0.6" fill="currentColor" />
    </Base>
  );
}

export function SunIcon(p: IconProps) {
  return (
    <Base {...p}>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2.5v2M12 19.5v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2.5 12h2M19.5 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
    </Base>
  );
}

export function MoonIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z" />
    </Base>
  );
}

export function SparkleIcon(p: IconProps) {
  return (
    <Base {...p}>
      <path d="M12 3l2.1 5.9L20 11l-5.9 2.1L12 19l-2.1-5.9L4 11l5.9-2.1L12 3z" />
    </Base>
  );
}

export function ConnectorCategoryIcon({
  category,
  size = 18,
}: {
  category: string;
  size?: number;
}) {
  if (category === 'private_server') return <ServerIcon size={size} />;
  if (category === 'cloud') return <CloudIcon size={size} />;
  return <HardDriveIcon size={size} />;
}

export function ConnectorBrandIcon({
  type,
  size = 20,
}: {
  type: string;
  size?: number;
}) {
  const norm = (type || '').toLowerCase();
  if (norm === 'gdrive' || norm === 'gdrive-sync') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <path d="M8.4 3.5h7.2l6.1 10.6-3.6 6.2H11l3.6-6.2L8.4 3.5z" fill="#FFBA00" />
        <path d="M8.4 3.5L2.3 14.1l3.6 6.2 6.1-10.6L8.4 3.5z" fill="#00AC47" />
        <path d="M5.9 20.3h12.2l3.6-6.2H9.5l-3.6 6.2z" fill="#0066DA" />
      </svg>
    );
  }
  if (norm === 'onedrive' || norm === 'onedrive-sync') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <path
          d="M9.6 7.5a5.3 5.3 0 0 1 9.6 2.3A3.8 3.8 0 0 1 18.8 17H7.2a4.3 4.3 0 0 1-.8-8.5 5.2 5.2 0 0 1 3.2-1z"
          fill="#0364B8"
        />
        <path
          d="M14.2 10.2a4.2 4.2 0 0 1 4.6 6.8H7.2a3.7 3.7 0 0 1-.4-7.4 4.7 4.7 0 0 1 7.4.6z"
          fill="#28A8EA"
        />
      </svg>
    );
  }
  if (norm === 'icloud') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <defs>
          <linearGradient id="bg-icloud-grad" x1="12" y1="5" x2="12" y2="19" gradientUnits="userSpaceOnUse">
            <stop stopColor="#5AC8FA" />
            <stop offset="1" stopColor="#007AFF" />
          </linearGradient>
        </defs>
        <path
          d="M6.8 18.5h10.8a4.2 4.2 0 0 0 .9-8.3 5.7 5.7 0 0 0-10.9-1.3A4.5 4.5 0 0 0 6.8 18.5z"
          fill="url(#bg-icloud-grad)"
        />
      </svg>
    );
  }
  if (norm === 'dropbox') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <path d="M7.5 3.8L2 7.3l5.5 3.5L12 7.3 7.5 3.8z" fill="#0061FF" />
        <path d="M16.5 3.8L12 7.3l4.5 3.5L22 7.3l-5.5-3.5z" fill="#0061FF" />
        <path d="M2 14.3l5.5 3.5L12 14.3l-4.5-3.5L2 14.3z" fill="#0061FF" />
        <path d="M16.5 10.8L12 14.3l4.5 3.5L22 14.3l-5.5-3.5z" fill="#0061FF" />
        <path d="M7.5 19l4.5-3.2L16.5 19 12 21.8 7.5 19z" fill="#0061FF" opacity="0.82" />
      </svg>
    );
  }
  if (norm === 'rclone') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="8.5" cy="12" r="5" stroke="#0EA5E9" strokeWidth="2.1" />
        <circle cx="15.5" cy="12" r="5" stroke="#38BDF8" strokeWidth="2.1" />
        <circle cx="12" cy="12" r="1.7" fill="#0EA5E9" />
      </svg>
    );
  }
  if (norm === 'server') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <rect x="3" y="4" width="18" height="6.2" rx="2" fill="#007AFF" fillOpacity="0.18" stroke="#007AFF" strokeWidth="1.7" />
        <rect x="3" y="13.8" width="18" height="6.2" rx="2" fill="#007AFF" fillOpacity="0.18" stroke="#007AFF" strokeWidth="1.7" />
        <circle cx="7" cy="7.1" r="1.1" fill="#007AFF" />
        <circle cx="7" cy="16.9" r="1.1" fill="#34C759" />
        <path d="M11 7.1h6M11 16.9h6" stroke="#007AFF" strokeWidth="1.6" strokeLinecap="round" />
      </svg>
    );
  }
  if (norm === 'sftp') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <rect x="3" y="4.5" width="18" height="15" rx="3" fill="#10B981" fillOpacity="0.15" stroke="#10B981" strokeWidth="1.7" />
        <path d="M7.5 9.5l3 2.5-3 2.5" stroke="#10B981" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
        <path d="M12.5 14.5h4" stroke="#10B981" strokeWidth="1.8" strokeLinecap="round" />
      </svg>
    );
  }
  if (norm === 'webdav') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="12" cy="12" r="8.5" fill="#6366F1" fillOpacity="0.14" stroke="#6366F1" strokeWidth="1.7" />
        <ellipse cx="12" cy="12" rx="3.8" ry="8.5" stroke="#6366F1" strokeWidth="1.5" />
        <path d="M4 12h16" stroke="#6366F1" strokeWidth="1.5" />
      </svg>
    );
  }
  if (norm === 's3') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <path d="M12 3.2l8 4.2v9.2l-8 4.2-8-4.2V7.4l8-4.2z" fill="#F59E0B" fillOpacity="0.18" stroke="#F59E0B" strokeWidth="1.7" strokeLinejoin="round" />
        <path d="M12 11.6l8-4.2M12 11.6L4 7.4M12 11.6v9.2" stroke="#F59E0B" strokeWidth="1.5" />
      </svg>
    );
  }
  if (norm === 'mount') {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <rect x="3" y="5" width="18" height="9" rx="2.2" fill="#8E8E93" fillOpacity="0.16" stroke="#8E8E93" strokeWidth="1.7" />
        <path d="M12 14v4M7 18h10" stroke="#8E8E93" strokeWidth="1.7" strokeLinecap="round" />
        <circle cx="17" cy="9.5" r="1.1" fill="#34C759" />
      </svg>
    );
  }
  return <HardDriveIcon size={size} style={{ color: '#8E8E93' }} />;
}
