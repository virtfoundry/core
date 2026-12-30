import clsx from 'clsx';

import logoLight from '../assets/logo-virtfoundry-light.png';
import logoDark from '../assets/logo-virtfoundry-dark.png';
import iconLight from '../assets/virtfoundry-icon-light.png';
import iconDark from '../assets/virtfoundry-icon-dark.png';

const LOGO_ASSETS = [logoLight, logoDark, iconLight, iconDark];

let logosPreloaded = false;
function preloadLogos() {
  if (logosPreloaded || typeof document === 'undefined') return;
  logosPreloaded = true;
  for (const src of LOGO_ASSETS) {
    const img = new Image();
    img.src = src;
  }
}
preloadLogos();

type VirtFoundryLogoProps = {
  /** Logo height in px (ignored when fullWidth). */
  height?: number;
  className?: string;
  /** Force dark-style logo (e.g. login hero on blue). */
  variant?: 'light' | 'dark';
  /** Sidebar collapsed: show only the cube mark. */
  iconOnly?: boolean;
  /** Fill the container width (sidebar header). */
  fullWidth?: boolean;
};

function LogoStack({
  lightSrc,
  darkSrc,
  variant,
  alt,
  className,
  imgClass,
  imgStyle,
  containerStyle,
  layout = 'inline',
}: {
  lightSrc: string;
  darkSrc: string;
  variant?: 'light' | 'dark';
  alt: string;
  className?: string;
  imgClass: string;
  imgStyle?: React.CSSProperties;
  containerStyle?: React.CSSProperties;
  layout?: 'inline' | 'block';
}) {
  // CSS follows the class on <html>, so the logo also matches when the theme is "system".
  const lightClass = variant ? variant === 'dark' && 'hidden' : 'dark:hidden';
  const darkClass = variant ? variant === 'light' && 'hidden' : 'hidden dark:block';
  return (
    <span
      className={clsx(
        layout === 'block' ? 'block w-full' : 'inline-flex shrink-0 items-center overflow-hidden',
        className,
      )}
      style={containerStyle}
    >
      <img
        src={lightSrc}
        alt={alt}
        className={clsx(imgClass, lightClass)}
        style={imgStyle}
        decoding="sync"
        draggable={false}
      />
      <img
        src={darkSrc}
        alt={alt}
        className={clsx(imgClass, darkClass)}
        style={imgStyle}
        decoding="sync"
        draggable={false}
      />
    </span>
  );
}

export function VirtFoundryLogo({
  height = 32,
  className = '',
  variant,
  iconOnly = false,
  fullWidth = false,
}: VirtFoundryLogoProps) {
  const effectiveFullWidth = fullWidth && !iconOnly;

  const imgClass = clsx(
    'select-none block object-left',
    iconOnly
      ? 'object-cover h-full w-full'
      : effectiveFullWidth
        ? 'object-contain h-auto w-full'
        : 'object-contain h-auto w-auto max-w-full',
  );

  const imgStyle: React.CSSProperties | undefined = iconOnly
    ? undefined
    : effectiveFullWidth
      ? undefined
      : { height, width: 'auto' };

  if (iconOnly) {
    return (
      <LogoStack
        lightSrc={logoLight}
        darkSrc={logoDark}
        variant={variant}
        alt="VirtFoundry"
        className={clsx('overflow-hidden', className)}
        containerStyle={{ width: height, height, minWidth: height, minHeight: height }}
        imgClass={imgClass}
        imgStyle={imgStyle}
      />
    );
  }

  return (
    <LogoStack
      lightSrc={logoLight}
      darkSrc={logoDark}
      variant={variant}
      alt="VirtFoundry Cloud Orchestrator"
      layout={effectiveFullWidth ? 'block' : 'inline'}
      className={className}
      imgClass={imgClass}
      imgStyle={imgStyle}
    />
  );
}
