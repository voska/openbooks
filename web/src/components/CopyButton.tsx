import { useEffect, useRef, useState } from 'react';
import { IconCheck, IconCopy } from './Icons';

export interface CopyButtonProps {
  value: string;
  label?: string;
  ariaLabel?: string;
  mono?: boolean;
  className?: string;
}

/**
 * Copy-to-clipboard with Emil Kowalski's 160ms opacity + 2px blur crossfade
 * to a crisp checkmark for 1.5s.
 */
export function CopyButton({
  value,
  label,
  ariaLabel,
  mono = true,
  className = '',
}: CopyButtonProps) {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  const handleCopy = async (e: React.MouseEvent) => {
    e.stopPropagation();
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // Fallback for non-HTTPS local testing
      const ta = document.createElement('textarea');
      ta.value = value;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      try {
        document.execCommand('copy');
        setCopied(true);
        if (timerRef.current !== null) window.clearTimeout(timerRef.current);
        timerRef.current = window.setTimeout(() => setCopied(false), 1500);
      } finally {
        ta.remove();
      }
    }
  };

  return (
    <button
      type="button"
      className={`copy-btn ${mono ? 'mono' : ''} ${copied ? 'copy-btn-copied' : ''} ${className}`}
      aria-label={ariaLabel ?? (copied ? 'Copied' : `Copy ${label ?? value}`)}
      title={copied ? 'Copied' : `Copy ${value}`}
      onClick={(e) => void handleCopy(e)}
    >
      {label !== undefined && <span className="copy-btn-text">{label}</span>}
      <span className="copy-icon-stack" aria-hidden="true">
        <span className={`copy-icon-layer ${copied ? 'copy-icon-hidden' : 'copy-icon-visible'}`}>
          <IconCopy size={13} />
        </span>
        <span className={`copy-icon-layer ${copied ? 'copy-icon-visible' : 'copy-icon-hidden'}`}>
          <IconCheck size={13} />
        </span>
      </span>
    </button>
  );
}
