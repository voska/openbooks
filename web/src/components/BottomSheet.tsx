import { useEffect, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

export interface BottomSheetProps {
  open: boolean;
  onClose: () => void;
  ariaLabel: string;
  children: ReactNode;
}

/** Crisp portal-rendered mobile bottom sheet (220ms slide-up per v3 §7). */
export function BottomSheet({ open, onClose, ariaLabel, children }: BottomSheetProps) {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open || typeof document === 'undefined') return null;

  return createPortal(
    <div
      className="mobile-sheet-backdrop"
      role="presentation"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="mobile-sheet" role="dialog" aria-modal="true" aria-label={ariaLabel}>
        <div className="mobile-sheet-handle" aria-hidden="true" />
        <div className="mobile-sheet-body">{children}</div>
      </div>
    </div>,
    document.body,
  );
}
