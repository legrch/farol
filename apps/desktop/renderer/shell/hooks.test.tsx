import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { sidebarPreferenceKey } from "../sidebar";
import {
  useScrollPositions,
  useSidebarPreference,
  useWindowKeys,
} from "./hooks";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
afterEach(() => localStorage.clear());

const mount = () => createRoot(document.createElement("div"));

it("toggles the sidebar once to the saved preference, then saves", () => {
  localStorage.setItem(sidebarPreferenceKey, "rail");
  const facade = { toggleSidebar: vi.fn() } as unknown as RendererFacade;
  function Frame({ sidebar }: { sidebar: "full" | "rail" }) {
    useSidebarPreference(facade, sidebar, "current");
    return null;
  }
  const root = mount();
  act(() => root.render(<Frame sidebar="full" />));
  expect(facade.toggleSidebar).toHaveBeenCalledExactlyOnceWith(false);
  act(() => root.render(<Frame sidebar="rail" />));
  act(() => root.render(<Frame sidebar="full" />));
  expect(localStorage.getItem(sidebarPreferenceKey)).toBe("full");
  expect(facade.toggleSidebar).toHaveBeenCalledOnce();
  act(() => root.unmount());
});

it("opens the search on ⌘K and leaves the sheet on Escape, once each", () => {
  const facade = {
    overlay: vi.fn(),
    dismissOverlay: vi.fn(),
  } as unknown as RendererFacade;
  function Frame() {
    useWindowKeys(facade);
    return null;
  }
  const root = mount();
  act(() => root.render(<Frame />));
  const press = (key: string, extra: KeyboardEventInit = {}) =>
    window.dispatchEvent(new KeyboardEvent("keydown", { key, ...extra }));
  for (const ignored of [{ repeat: true }, { isComposing: true }]) {
    press("k", { metaKey: true, ...ignored });
    press("Escape", ignored);
  }
  press("k", { metaKey: true });
  press("Escape");
  expect(facade.overlay).toHaveBeenCalledExactlyOnceWith("search");
  expect(facade.dismissOverlay).toHaveBeenCalledOnce();
  act(() => root.unmount());
});

it("restores each destination's own place", () => {
  const home = {} as WindowSnapshot["destination"];
  const activity = {} as WindowSnapshot["destination"];
  const host = document.createElement("div");
  const root = createRoot(host);
  function Page({ at }: { at: WindowSnapshot["destination"] }) {
    const scroll = useScrollPositions(at);
    return <main ref={scroll.ref} onScrollCapture={scroll.onScrollCapture} />;
  }
  act(() => root.render(<Page at={home} />));
  const main = host.querySelector("main")!;
  act(() => {
    main.scrollTop = 40;
    main.dispatchEvent(new Event("scroll"));
  });
  act(() => root.render(<Page at={activity} />));
  expect(main.scrollTop).toBe(0);
  act(() => root.render(<Page at={home} />));
  expect(main.scrollTop).toBe(40);
  act(() => root.unmount());
});
