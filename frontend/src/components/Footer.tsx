import React from "react";
import type { ToastState } from "../types";

interface FooterProps {
  toast: ToastState | null;
  hotkey: string;
  onOpenTUI: () => void;
}

export const Footer: React.FC<FooterProps> = ({ toast, hotkey, onOpenTUI }) => {
  return (
    <footer className="pk-footer">
      <div className="pk-toast-area" aria-live="polite">
        {toast ? (
          <span className={`pk-toast pk-toast-${toast.kind}`} title={toast.message}>
            {toast.message}
          </span>
        ) : (
          <span className="pk-footer-hint">
            <span className="mono">/</span> Search · <span className="mono">Esc</span> Hide
            {hotkey ? ` · ${hotkey}` : ""}
          </span>
        )}
      </div>

      <button
        type="button"
        className="pk-tui-btn"
        onClick={onOpenTUI}
        title="Launch full terminal UI"
      >
        <span>TUI ↗</span>
      </button>
    </footer>
  );
};
