import { useEffect, useRef, type ReactNode } from 'react';
import { IconX } from './Icons';

export interface DrawerProps {
  open: boolean;
  onClose: () => void;
  title: string;
  subtitle?: string;
  /** Optional canonical domain icon rendered cleanly next to the drawer title. */
  icon?: ReactNode;
  /** 480px: payment/account/rule/counterparty/inspector; 560px: import/detail; 720px: composers */
  size?: 480 | 560 | 720;
  /** Focus the first input inside .drawer-body on open (default true; disable for inspectors with comboboxes). */
  autoFocusField?: boolean;
  footer?: ReactNode;
  children: ReactNode;
}

/**
 * Native <dialog>-backed slide-over drawer (full-height sheet on mobile).
 * Focuses the first form field in .drawer-body on desktop (skipping touch devices
 * so the software keyboard doesn't pop unprompted, avoiding a heavy focus ring on Close).
 */
export function Drawer({
  open,
  onClose,
  title,
  subtitle,
  icon,
  size = 560,
  autoFocusField = true,
  footer,
  children,
}: DrawerProps) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const bodyRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const el = dialogRef.current;
    if (!el) return;
    if (open) {
      if (!el.open) {
        el.showModal();
        const isCoarse =
          typeof window !== 'undefined' &&
          window.matchMedia &&
          window.matchMedia('(pointer: coarse)').matches;
        if (!isCoarse) {
          const firstField = autoFocusField
            ? bodyRef.current?.querySelector<HTMLElement>(
                'input:not([type="hidden"]):not([disabled]), select:not([disabled]), textarea:not([disabled])',
              )
            : null;
          if (firstField) {
            firstField.focus({ preventScroll: true });
          } else {
            el.setAttribute('tabindex', '-1');
            el.focus({ preventScroll: true });
          }
        }
      }
    } else if (el.open) {
      el.close();
    }
  }, [open, autoFocusField]);

  if (!open) return null;

  return (
    <dialog
      ref={dialogRef}
      className={`drawer-dialog drawer-size-${size}`}
      aria-labelledby="drawer-heading"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="drawer-surface">
        <header className="drawer-head">
          <div style={{ display: 'flex', alignItems: 'center', gap: '10px', minWidth: 0 }}>
            {icon && <span className="drawer-head-icon">{icon}</span>}
            <div style={{ minWidth: 0 }}>
              <h2 id="drawer-heading" className="t-card truncate">
                {title}
              </h2>
              {subtitle && <div className="t-meta muted truncate">{subtitle}</div>}
            </div>
          </div>
          <button
            type="button"
            className="icon-btn"
            aria-label={`Close ${title}`}
            onClick={onClose}
          >
            <IconX size={16} />
          </button>
        </header>
        <div ref={bodyRef} className="drawer-body">
          {children}
        </div>
        {footer && <footer className="drawer-foot">{footer}</footer>}
      </div>
    </dialog>
  );
}
