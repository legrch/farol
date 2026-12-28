// What the frame does with the window itself.
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type UIEvent,
} from "react";
import { isCompactShell } from "../../../../src/pkg/shell-layout/geometry";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { keepFocus } from "../kit/focus";
import { sidebarPreferenceKey } from "./sidebar";

export function useKeptFocus() {
  const frame = useRef<HTMLDivElement>(null);
  useEffect(() => keepFocus(frame.current!), []);
  return frame;
}

export function useCompactWindow(facade: RendererFacade): boolean {
  const [compactWindow, setCompactWindow] = useState(() =>
    isCompactShell(window.innerWidth),
  );
  useEffect(() => {
    const resize = () => {
      setCompactWindow(isCompactShell(window.innerWidth));
      facade.presentation();
    };
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, [facade]);
  return compactWindow;
}

// Ignore the retired page-list width. This preference controls only labels.
export function useSidebarPreference(
  facade: RendererFacade,
  sidebar: WindowSnapshot["sidebar"],
  status: WindowSnapshot["status"],
): void {
  const preferenceLoaded = useRef(false);
  useEffect(() => {
    if (status !== "current") return;
    if (!preferenceLoaded.current) {
      preferenceLoaded.current = true;
      try {
        const saved = localStorage.getItem(sidebarPreferenceKey);
        if ((saved === "full" || saved === "rail") && saved !== sidebar) {
          facade.toggleSidebar(false);
          return;
        }
      } catch {
        /* Retain the active preference when storage is unavailable. */
      }
    }
    try {
      localStorage.setItem(sidebarPreferenceKey, sidebar);
    } catch {
      /* Storage does not grant authority. */
    }
  }, [facade, sidebar, status]);
}

/** ⌘K opens the search, Escape leaves the sheet. */
export function useWindowKeys(facade: RendererFacade): void {
  useEffect(() => {
    const listener = (event: KeyboardEvent) => {
      if (event.isComposing || event.repeat) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        facade.overlay("search");
      } else if (event.key === "Escape") {
        facade.dismissOverlay();
      }
    };
    window.addEventListener("keydown", listener);
    return () => {
      window.removeEventListener("keydown", listener);
    };
  }, [facade]);
}

/** Each destination keeps its own place in the scrolled page. */
export function useScrollPositions(destination: WindowSnapshot["destination"]) {
  const ref = useRef<HTMLElement>(null);
  const positions = useRef(
    new WeakMap<WindowSnapshot["destination"], { top: number; left: number }>(),
  );
  useLayoutEffect(() => {
    if (ref.current) {
      const saved = positions.current.get(destination);
      ref.current.scrollTop = saved?.top ?? 0;
      ref.current.scrollLeft = saved?.left ?? 0;
    }
  }, [destination]);
  const onScrollCapture = (event: UIEvent<HTMLElement>) => {
    if (event.target !== event.currentTarget) return;
    // Save the displayed entry before navigation changes or clamps its DOM.
    positions.current.set(destination, {
      top: event.currentTarget.scrollTop,
      left: event.currentTarget.scrollLeft,
    });
  };
  return { ref, onScrollCapture };
}
