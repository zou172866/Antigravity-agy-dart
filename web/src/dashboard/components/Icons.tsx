import type { JSX } from 'preact';
import type { UIPalette, UIThemeMode } from '../../generated/api-contract';

export function SparkleIcon(): JSX.Element {
  return (
    <svg width="13" height="13" viewBox="0 0 16 16" fill="none" aria-hidden="true">
      <path
        d="M8 1.5l1.6 4.4L14 7.5l-4.4 1.6L8 13.5l-1.6-4.4L2 7.5l4.4-1.6L8 1.5z"
        stroke="currentColor"
        stroke-width="1.35"
        stroke-linejoin="round"
      />
    </svg>
  );
}

export function RefreshIcon(): JSX.Element {
  return (
    <svg width="13" height="13" viewBox="0 0 16 16" fill="none" aria-hidden="true">
      <path
        d="M13.2 8a5.2 5.2 0 1 1-1.4-3.55M13.5 2.5v2.6h-2.6"
        stroke="currentColor"
        stroke-width="1.4"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>
  );
}

export function WindowPopoutIcon(): JSX.Element {
  return (
    <svg
      class="popout-launch-icon"
      width="13"
      height="13"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      aria-hidden="true"
    >
      <path
        stroke-linecap="round"
        stroke-linejoin="round"
        d="M14 4h6m0 0v6m0-6L10 14M19 13v5a2 2 0 01-2 2H6a2 2 0 01-2-2V7a2 2 0 012-2h5"
      />
    </svg>
  );
}

export function ThemeModeIcon({
  mode,
  className = 'appearance-theme-icon',
}: {
  mode: UIThemeMode;
  className?: string;
}): JSX.Element {
  return (
    <svg
      class={className}
      width="12"
      height="12"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      aria-hidden="true"
    >
      {mode === 'light' ? (
        <>
          <circle cx="12" cy="12" r="4" />
          <path
            stroke-linecap="round"
            d="M12 2v2m0 16v2M4.93 4.93l1.41 1.41m11.32 11.32l1.41 1.41M2 12h2m16 0h2M4.93 19.07l1.41-1.41m11.32-11.32l1.41-1.41"
          />
        </>
      ) : mode === 'mocha' ? (
        <path
          stroke-linecap="round"
          stroke-linejoin="round"
          d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"
        />
      ) : (
        <>
          <circle cx="12" cy="12" r="9" />
          <path d="M12 3a9 9 0 0 1 0 18z" fill="currentColor" stroke="none" />
        </>
      )}
    </svg>
  );
}

export function CaretDownIcon({
  className = 'appearance-caret',
}: {
  className?: string;
}): JSX.Element {
  return (
    <svg
      class={className}
      width="10"
      height="10"
      viewBox="0 0 12 12"
      fill="none"
      stroke="currentColor"
      stroke-width="1.8"
      aria-hidden="true"
    >
      <path stroke-linecap="round" stroke-linejoin="round" d="M3 4.5L6 7.5L9 4.5" />
    </svg>
  );
}

export function CloseIcon(): JSX.Element {
  return (
    <svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
      <path
        d="M4 4l8 8M12 4l-8 8"
        stroke="currentColor"
        stroke-width="1.5"
        stroke-linecap="round"
      />
    </svg>
  );
}

export function PaletteGlyph({ palette, className = 'appearance-palette-icon' }: { palette: UIPalette; className?: string }): JSX.Element {
  switch (palette) {
    case 'macaron':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3" y="3" width="8" height="8" rx="2" fill="#FFC900" stroke="#141414" stroke-width="1.8" />
          <rect x="13" y="3" width="8" height="8" rx="2" fill="#FF90E8" stroke="#141414" stroke-width="1.8" />
          <rect x="3" y="13" width="8" height="8" rx="2" fill="#98F5FF" stroke="#141414" stroke-width="1.8" />
          <rect x="13" y="13" width="8" height="8" rx="2" fill="#B1FF6B" stroke="#141414" stroke-width="1.8" />
        </svg>
      );
    case 'sakura':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="9" fill="#FFE5EC" stroke="#FF8FAB" stroke-width="1.8" />
          <circle cx="9.2" cy="9.6" r="2.2" fill="#FF8FAB" />
          <circle cx="14.9" cy="9.9" r="1.9" fill="#FFC2D1" />
          <circle cx="12.2" cy="15.0" r="2.0" fill="#733146" />
        </svg>
      );
    case 'unit00':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3" y="3" width="18" height="18" rx="3" fill="#E9F5FD" stroke="#246EA8" stroke-width="1.8" />
          <path d="M3 7.5h18" stroke="#68A5D4" stroke-width="1.2" />
          <rect x="6.5" y="10.2" width="4.4" height="7.2" rx="1.6" stroke="#173A54" stroke-width="1.7" />
          <rect x="13.1" y="10.2" width="4.4" height="7.2" rx="1.6" stroke="#246EA8" stroke-width="1.7" />
          <circle cx="17.5" cy="5.3" r="1.1" fill="#C43B59" />
        </svg>
      );
    case 'kairos':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="9" fill="#191F2B" stroke="#07090D" stroke-width="2" />
          <path d="M7.6 16.8L12 6.4L16.4 16.8" stroke="#FFB900" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" />
          <circle cx="12" cy="14.2" r="1.6" fill="#00D2FF" />
        </svg>
      );
    case 'pandora':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="9" fill="#FFCC00" stroke="#141414" stroke-width="2" />
          <path d="M7.6 16.8L12 6.4L16.4 16.8" stroke="#141414" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" />
          <circle cx="12" cy="14.2" r="1.6" fill="#11CCCF" stroke="#141414" stroke-width="1" />
        </svg>
      );
    case 'echo3':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="9" fill="#0E0B26" stroke="#11CCCF" stroke-width="2" />
          <path d="M7.6 16.8L12 6.4L16.4 16.8" stroke="#11CCCF" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" />
          <circle cx="12" cy="14.2" r="1.6" fill="#FCB100" />
        </svg>
      );
    case 'candy':
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3" y="3" width="18" height="18" rx="3.5" fill="#F4F4F0" stroke="#141414" stroke-width="1.8" />
          <path d="M3 6.5A3.5 3.5 0 0 1 6.5 3h11A3.5 3.5 0 0 1 21 6.5V9H3V6.5z" fill="#98F5FF" stroke="#141414" stroke-width="1.8" />
          <circle cx="7.2" cy="6.2" r="1.3" fill="#FF90E8" stroke="#141414" stroke-width="0.9" />
          <rect x="6" y="11.6" width="5.4" height="6.2" rx="1.3" fill="#B1FF6B" stroke="#141414" stroke-width="1.4" />
          <rect x="13" y="11.6" width="5" height="6.2" rx="1.3" fill="#FFC900" stroke="#141414" stroke-width="1.4" />
        </svg>
      );
    case 'classic':
    default:
      return (
        <svg class={className} width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
          <rect x="3.5" y="3.5" width="7" height="7" rx="1.8" />
          <rect x="13.5" y="3.5" width="7" height="7" rx="1.8" />
          <rect x="3.5" y="13.5" width="7" height="7" rx="1.8" />
          <rect x="13.5" y="13.5" width="7" height="7" rx="1.8" />
        </svg>
      );
  }
}
