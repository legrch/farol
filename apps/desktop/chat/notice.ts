import type { BrowserWindow } from "electron";
import { channels } from "../../../src/pkg/ipc/channels";
import {
  PAGE_NOTICE_ARM_MS,
  PageNoticeRequestSchema,
  type PageNotice,
} from "../../../src/pkg/ipc/runtime";

// What the window says about the embedded page, and the one step it offers.
// A refused address is kept here only: the window is told the site's name, and
// the address is never logged.

const ADDRESS_LIMIT = 4_096;

// An ordinary https address: a named public host and no credentials.
function ordinary(value: string): URL | null {
  if (value.length > ADDRESS_LIMIT) return null;
  const parsed = URL.parse(value);
  if (
    parsed === null ||
    parsed.protocol !== "https:" ||
    parsed.username !== "" ||
    parsed.password !== ""
  )
    return null;
  const host = parsed.hostname.replace(/\.$/u, "");
  return host.length > 253 ||
    !host.includes(".") ||
    /^[\d.]+$/u.test(host) ||
    host.startsWith("[") ||
    /\.(local|localhost|internal)$/u.test(host)
    ? null
    : parsed;
}

export function createPageNotice(now: () => number = () => performance.now()) {
  let shownAt = 0;
  let shown: PageNotice | null = null;
  let address: string | null = null;
  let count = 0;
  // The page may speak by itself once in a document, so that it can neither
  // repeat a notice nor move itself about.
  let pageSpoke = false;
  let publish: (notice: PageNotice | null) => void = () => {};

  const set = (
    next: Omit<PageNotice, "id"> | null,
    url: string | null = null,
  ): void => {
    shown = next === null ? null : { id: ++count, ...next };
    address = url;
    shownAt = now();
    publish(shown);
  };

  return {
    current: (): PageNotice | null => shown,
    follow(next: (notice: PageNotice | null) => void): void {
      publish = next;
    },
    refused(url: string, byOwner: boolean): void {
      if (!byOwner) {
        // Nor does it replace the owner's own.
        if (shown !== null || pageSpoke) return;
        pageSpoke = true;
        set({ kind: "address-refused" });
        return;
      }
      const offered = ordinary(url);
      set(
        {
          kind: "link-refused",
          ...(offered ? { origin: offered.origin } : {}),
        },
        offered?.href ?? null,
      );
    },
    /** Another document took the page's place. */
    left(): void {
      pageSpoke = false;
      // What became of the saved conversation is not said of a document.
      if (
        shown !== null &&
        shown.kind !== "conversation-set-aside" &&
        shown.kind !== "conversation-unread"
      )
        set(null);
    },
    conversationSetAside(): void {
      set({ kind: "conversation-set-aside" });
    },
    conversationUnread(): void {
      set({ kind: "conversation-unread" });
    },
    signInFailed(): void {
      if (shown?.kind !== "sign-in-failed") set({ kind: "sign-in-failed" });
    },
    /** The window's request. Each step runs once, for the notice it names. */
    answer(
      request: unknown,
      effects: Readonly<{
        openExternal: (url: string) => unknown;
        // Whether the page is being loaded anew.
        again: () => boolean;
        // The owner has had it said that a file was set aside.
        told: () => unknown;
      }>,
    ): PageNotice | null {
      const parsed = PageNoticeRequestSchema.safeParse(request);
      if (!parsed.success) return shown;
      if (parsed.data.action === "read") {
        if (shown?.kind === "conversation-set-aside") void effects.told();
        return shown;
      }
      if (parsed.data.id !== shown?.id) return shown;
      const { action } = parsed.data;
      if (action !== "dismiss" && now() - shownAt < PAGE_NOTICE_ARM_MS)
        return shown;
      const open = action === "open" ? address : null;
      if (action === "again") {
        // The line stays when nothing could be done.
        if (shown.kind !== "sign-in-failed" || !effects.again()) return shown;
      } else if (action === "open" && open === null) return shown;
      // Only a dismissal reaches here for this one: it has no step.
      if (shown.kind === "conversation-set-aside") void effects.told();
      set(null);
      if (open !== null) void effects.openExternal(open);
      return shown;
    },
  };
}
export type PageNoticeOwner = ReturnType<typeof createPageNotice>;

/** Joins the notice to the window and to the two steps it can run, and returns
 * what answers the window's requests. */
export function bindPageNotice(
  notice: PageNoticeOwner,
  host: Readonly<{
    window: () => BrowserWindow | null;
    // A notice moves the page down.
    applyLayout: () => void;
    openExternal: (url: string) => Promise<unknown>;
    again: () => boolean | undefined;
    // Keeps that the owner was told of a file set aside.
    conversationTold: () => Promise<void>;
  }>,
): (request: unknown) => PageNotice | null {
  notice.follow((next) => {
    host.window()?.webContents.send(channels.pageNoticeState, next);
    host.applyLayout();
  });
  return (request) =>
    notice.answer(request, {
      openExternal: (url) => void host.openExternal(url).catch(() => {}),
      again: () => host.again() ?? false,
      told: () => void host.conversationTold().catch(() => {}),
    });
}
