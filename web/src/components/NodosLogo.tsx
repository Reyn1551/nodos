export type NodosLogoVariant =
  | 'tension-arc'
  | 'split-monolith'
  | 'orbital-pulse'
  | 'triad-grid'

interface NodosLogoProps {
  variant?: NodosLogoVariant
  size?: number
  className?: string
}

export function NodosLogo({
  variant = 'tension-arc',
  size = 30,
  className = '',
}: NodosLogoProps) {
  switch (variant) {
    case 'tension-arc':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 36 36"
          fill="none"
          xmlns="http://www.w3.org/2000/svg"
          className={className}
        >
          <path
            d="M9.5 25C9.5 14.8 15.8 10.5 26.5 10.5"
            stroke="var(--color-ink-primary)"
            strokeWidth="3.2"
            strokeLinecap="round"
          />
          <circle cx="9.5" cy="25.5" r="4.8" fill="var(--color-ink-primary)" />
          <circle cx="26.5" cy="10.5" r="4.3" fill="var(--color-brand)" />
        </svg>
      )

    case 'orbital-pulse':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 36 36"
          fill="none"
          xmlns="http://www.w3.org/2000/svg"
          className={className}
        >
          <path
            d="M17.5 7.5A10.5 10.5 0 1 0 28.5 18.5"
            stroke="var(--color-ink-primary)"
            strokeWidth="3.2"
            strokeLinecap="round"
          />
          <circle cx="25.5" cy="10.5" r="4" fill="var(--color-brand)" />
        </svg>
      )

    case 'triad-grid':
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 36 36"
          fill="none"
          xmlns="http://www.w3.org/2000/svg"
          className={className}
        >
          <rect x="6" y="7" width="13.5" height="7.5" rx="3.75" fill="var(--color-ink-primary)" />
          <circle cx="26.2" cy="10.75" r="4.25" fill="var(--color-brand)" />
          <circle cx="10.25" cy="25.25" r="4.25" fill="var(--color-ink-primary)" />
          <rect x="16.5" y="21.5" width="13.5" height="7.5" rx="3.75" fill="var(--color-ink-primary)" />
        </svg>
      )

    case 'split-monolith':
    default:
      return (
        <svg
          width={size}
          height={size}
          viewBox="0 0 36 36"
          fill="none"
          xmlns="http://www.w3.org/2000/svg"
          className={className}
        >
          <rect x="6.5" y="7" width="5.2" height="22" rx="2.6" fill="var(--color-ink-primary)" />
          <path
            d="M14.2 8.8C13.7 7.6 14.6 6.5 15.8 6.8C16.6 7 17.2 7.5 17.5 8.3L22.5 21.8V26.4C22.5 27.8 21.3 29 19.9 29C18.9 29 18 28.3 17.6 27.3L14.2 8.8Z"
            fill="var(--color-ink-primary)"
          />
          <rect x="24.3" y="16" width="5.2" height="13" rx="2.6" fill="var(--color-ink-primary)" />
          <circle cx="26.9" cy="10" r="3.2" fill="var(--color-brand)" />
        </svg>
      )
  }
}
