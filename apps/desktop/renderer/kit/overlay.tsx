import { useEffect, useRef, type ReactNode, type RefObject } from "react";
import { Icon } from "./icon";

// What opened each sheet, so a sheet opened from it returns there too.
const openers = new WeakMap<Element, Element | null>();
function opener(): Element | null {
  const active = document.activeElement;
  const sheet = active?.closest("dialog");
  return (sheet && openers.get(sheet)) || active;
}

export function Overlay({
  title,
  children,
  onClose,
  initialFocus,
  showClose = true,
  className,
}: {
  title: string;
  showClose?: boolean;
  children: ReactNode;
  onClose: () => void;
  initialFocus?: RefObject<HTMLElement | null>;
  className?: string;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const close = useRef(onClose);
  // Capture before React commits autofocus descendants, including StrictMode.
  const trigger = useRef(opener());
  close.current = onClose;
  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    const restore = trigger.current;
    openers.set(dialog, restore);
    dialog.showModal();
    const target = initialFocus?.current;
    if (target && dialog.contains(target)) target.focus();
    return () => {
      dialog.close();
      if (restore instanceof HTMLElement && restore.isConnected)
        restore.focus();
    };
  }, [initialFocus]);
  return (
    <dialog
      ref={ref}
      className={className ? `sheet ${className}` : "sheet"}
      aria-label={title}
      onCancel={(event) => {
        event.preventDefault();
        close.current();
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) close.current();
      }}
    >
      <div className="sheet-content">
        <div className="section-heading">
          <h2>{title}</h2>
          {showClose && (
            <button aria-label="Close" onClick={onClose}>
              <Icon name="close" />
            </button>
          )}
        </div>
        {children}
      </div>
    </dialog>
  );
}
