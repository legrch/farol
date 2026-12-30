import { canonicalChatGptConversationUrl } from "../policy";

type ConversationContents = Readonly<{
  getURL: () => string;
  isDestroyed: () => boolean;
}>;

type ConversationSurface<Contents> = Readonly<{
  webContents: Contents;
  isDestroyed: () => boolean;
}>;

/**
 * The route still holds these contents as its own live window: not closing,
 * not replaced, not destroyed.
 */
export function routeOwnsContents<Contents>(
  disposing: boolean,
  surface: ConversationSurface<Contents> | null,
  contents: Contents,
): boolean {
  return (
    !disposing &&
    surface !== null &&
    !surface.isDestroyed() &&
    surface.webContents === contents
  );
}

type ConversationUrlPorts<Contents> = Readonly<{
  surface: () => ConversationSurface<Contents> | null;
  disposing: () => boolean;
  loaded: () => boolean;
  entryUrl: () => string;
  // The route's own write: the conversation the route will reopen.
  setEntryUrl: (url: string) => void;
  e2eOrigin: () => string | null;
  homeUrl: string;
  // The owner's conversation listener, if the route was given one.
  changed: () => ((conversationUrl: string | null) => void) | undefined;
}>;

export type ConversationUrls<Contents> = Readonly<{
  // The canonical address of the contents; remembered when the route owns them.
  capture: (contents: Contents) => string | null;
  // Tells the owner which conversation the route is now on.
  report: (contents: Contents) => void;
  // The address of the loaded window, or null.
  current: () => string | null;
  // The address the route would reopen.
  retained: () => string | null;
}>;

export function createConversationUrls<Contents extends ConversationContents>(
  ports: ConversationUrlPorts<Contents>,
): ConversationUrls<Contents> {
  const capture = (contents: Contents): string | null => {
    if (contents.isDestroyed()) return null;
    const canonical = canonicalChatGptConversationUrl(
      contents.getURL(),
      ports.e2eOrigin(),
    );
    if (
      canonical !== null &&
      !ports.disposing() &&
      ports.surface()?.webContents === contents
    ) {
      ports.setEntryUrl(canonical);
    }
    return canonical;
  };
  return {
    capture,
    report: (contents) => {
      const changed = ports.changed();
      if (
        !changed ||
        !routeOwnsContents(ports.disposing(), ports.surface(), contents)
      ) {
        return;
      }
      const canonical = capture(contents);
      if (canonical !== null) {
        changed(canonical);
        return;
      }
      try {
        const current = new URL(contents.getURL());
        const home = new URL(ports.homeUrl);
        const currentPath = current.pathname.replace(/\/$/u, "") || "/";
        const homePath = home.pathname.replace(/\/$/u, "") || "/";
        if (current.origin === home.origin && currentPath === homePath) {
          ports.setEntryUrl(ports.homeUrl);
          changed(null);
        }
      } catch {
        // Navigation policy owns malformed or unsupported URLs. They never
        // alter a retained conversation binding.
      }
    },
    current: () => {
      const candidate = ports.surface();
      if (!candidate || candidate.isDestroyed() || !ports.loaded()) {
        return null;
      }
      return capture(candidate.webContents);
    },
    retained: () =>
      canonicalChatGptConversationUrl(ports.entryUrl(), ports.e2eOrigin()),
  };
}
