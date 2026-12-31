import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';

export interface SegmentedOption<T extends string> {
  value: T;
  label: ReactNode;
  ariaLabel?: string;
  count?: number;
}

export interface SegmentedProps<T extends string> {
  options: Array<SegmentedOption<T>>;
  value: T;
  onChange: (value: T) => void;
  variant?: 'tabs' | 'pill' | 'underline';
  ariaLabel: string;
  className?: string;
}

/**
 * Crisp instant-switch segmented / underline tab control (zero sliding animation per v3 §7).
 * Supports horizontal scroll with right-edge indicator on narrow viewports.
 */
export function Segmented<T extends string>({
  options,
  value,
  onChange,
  variant = 'pill',
  ariaLabel,
  className = '',
}: SegmentedProps<T>) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const [fadeRight, setFadeRight] = useState(false);

  const checkScrollFade = useCallback(() => {
    const scroller = scrollRef.current;
    if (!scroller) return;
    setFadeRight(scroller.scrollWidth - scroller.clientWidth - scroller.scrollLeft > 4);
  }, []);

  useEffect(() => {
    checkScrollFade();
    const scroller = scrollRef.current;
    if (!scroller || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(checkScrollFade);
    ro.observe(scroller);
    return () => ro.disconnect();
  }, [checkScrollFade, options]);

  return (
    <div
      ref={scrollRef}
      onScroll={checkScrollFade}
      className={`seg-scroll seg-scroll-${variant} ${fadeRight ? 'seg-scroll-fade-right' : ''} ${className}`}
    >
      <div className={`seg seg-${variant}`} role="tablist" aria-label={ariaLabel}>
        {options.map((opt) => {
          const active = opt.value === value;
          return (
            <button
              key={opt.value}
              type="button"
              role="tab"
              aria-selected={active}
              aria-label={opt.ariaLabel}
              className={`seg-btn ${active ? 'seg-btn-active' : ''}`}
              onClick={() => onChange(opt.value)}
            >
              <span className="seg-label">{opt.label}</span>
              {opt.count !== undefined && opt.count > 0 && (
                <span className="seg-count num">{opt.count}</span>
              )}
            </button>
          );
        })}
      </div>
    </div>
  );
}
