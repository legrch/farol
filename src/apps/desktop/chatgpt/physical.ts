import type { Session } from "electron";
import { chatGptAccountProbeScript } from "../../../../apps/desktop/chat/account";
import { observeBoundChatGptAccount } from "../../../../apps/desktop/chat/observation";
import type {
  ChatGptPhysicalApi,
  PhysicalBinding,
} from "../../../../apps/desktop/physical/api";
import { ChatGptPhysical } from "../../../../apps/desktop/physical/chatgpt";
import type { PhysicalSurface } from "../../../../apps/desktop/physical/port";
import type { LiveRoute } from "./live";
import { routePartition } from "./options";
import {
  physicalCancelScript,
  physicalObserveScript,
  physicalPrepareProbeScript,
  physicalSendScript,
  physicalVerifySendScript,
} from "./page";
import { canonicalChatGptConversationUrl } from "./policy";
import type { ChatGptRouteSurface } from "./surface";

export type PhysicalPorts = Readonly<{
  live: LiveRoute;
  // The session the route opened its window in, or null.
  session: () => Session | null;
  dispose: () => void;
}>;

/**
 * The route's page as the native chat adapter holds it: which window, which
 * document, which conversation. Physical generations only: no queue, turn
 * state, journal or retry decision.
 */
export function createPhysicalView(ports: PhysicalPorts) {
  const { live } = ports;
  const { options } = live;
  let view: ChatGptRouteSurface | null = null;
  let viewGeneration = 0;
  let api: ChatGptPhysicalApi | null = null;

  const snapshot = (): PhysicalSurface | null => {
    const candidate = live.surface();
    const routeSession = ports.session();
    if (
      !candidate ||
      candidate.isDestroyed() ||
      candidate.webContents.isDestroyed() ||
      !live.loaded() ||
      !routeSession ||
      candidate.webContents.session !== routeSession ||
      !Number.isSafeInteger(candidate.webContents.id) ||
      candidate.webContents.id <= 0
    )
      return null;
    const url = candidate.webContents.getURL();
    const saved = canonicalChatGptConversationUrl(url, options.e2eOrigin);
    try {
      if (new URL(url).origin !== new URL(options.homeUrl).origin) return null;
    } catch {
      return null;
    }
    if (url !== options.homeUrl && (!saved || url !== saved)) return null;
    if (view !== candidate) {
      view = candidate;
      viewGeneration += 1;
    }
    const common = {
      viewId: String(candidate.webContents.id),
      viewGeneration,
      documentGeneration: live.physicalGeneration(),
      partition: routePartition(options),
    };
    const binding: PhysicalBinding = saved
      ? {
          ...common,
          phase: "conversation",
          url: saved,
          conversationId: new URL(saved).pathname.split("/").at(-1)!,
        }
      : { ...common, phase: "home", url, conversationId: null };
    return {
      handle: candidate,
      binding,
      isDestroyed: () => candidate.webContents.isDestroyed(),
    };
  };

  // Explicit observation of the existing signed-in surface, without opening,
  // navigating or granting approval. The host retains the returned binding.
  const observeAccount = () =>
    observeBoundChatGptAccount({
      e2eOrigin: options.e2eOrigin,
      snapshot,
      read: async (surface) => {
        const candidate = live.surface();
        if (
          !candidate ||
          candidate !== surface.handle ||
          candidate.webContents.isDestroyed()
        )
          throw new Error("PHYSICAL_BINDING_LOST");
        return candidate.webContents.executeJavaScript(
          chatGptAccountProbeScript(options.e2eOrigin),
          false,
        );
      },
    });

  // Internal native adapter seam. Go's caller supplies a full original lease
  // guard on every call; this API never allocates, focuses or runs a Task.
  const createApi = (): ChatGptPhysicalApi => {
    const owned = (surface: PhysicalSurface): ChatGptRouteSurface => {
      const candidate = live.surface();
      if (
        !candidate ||
        candidate !== surface.handle ||
        candidate.isDestroyed() ||
        candidate.webContents.isDestroyed()
      )
        throw new Error("PHYSICAL_BINDING_LOST");
      return candidate;
    };
    const contentProfile =
      options.physicalContentProfile ?? "message-anchors-v1";
    const pagePolicy = {
      contentProfile,
      e2eOrigin: options.e2eOrigin,
      ...(options.accountObservationProfile
        ? { accountObservationProfile: options.accountObservationProfile }
        : {}),
    };
    return new ChatGptPhysical({
      qualified: () =>
        options.publicOutputProfile === "message-anchors-v1" &&
        (contentProfile === "message-anchors-v1" ||
          (options.e2eOrigin !== null &&
            options.partition === "persist:farol-dev-chatgpt")),
      snapshot,
      homeUrl: options.homeUrl,
      conversationUrl: (cid) => {
        if (!/^[A-Za-z0-9_-]{1,256}$/.test(cid)) return null;
        const page = new URL(options.homeUrl);
        page.pathname = `${page.pathname.replace(/\/$/, "")}/c/${cid}`;
        page.search = "";
        page.hash = "";
        return canonicalChatGptConversationUrl(page.href, options.e2eOrigin);
      },
      load: async (surface, url) => {
        await owned(surface).loadURL(url);
      },
      prepareProbe: (surface, binding) =>
        owned(surface).webContents.executeJavaScript(
          physicalPrepareProbeScript(binding, pagePolicy),
          false,
        ),
      verifySend: (surface, input) =>
        owned(surface).webContents.executeJavaScript(
          physicalVerifySendScript(input, pagePolicy),
          false,
        ),
      send: (surface, input) =>
        owned(surface).webContents.executeJavaScript(
          physicalSendScript(input, pagePolicy),
          true,
        ),
      observe: (surface, input) =>
        owned(surface).webContents.executeJavaScript(
          physicalObserveScript(input, contentProfile, pagePolicy),
          false,
        ),
      cancel: (surface, input) =>
        owned(surface).webContents.executeJavaScript(
          physicalCancelScript(input, contentProfile, pagePolicy),
          true,
        ),
      destroy: async (surface, deadline) => {
        const candidate = owned(surface);
        const contents = candidate.webContents;
        // Install the exact native receipt listener before the one disposal.
        await new Promise<void>((resolve, reject) => {
          const finished = () => {
            clearTimeout(timer);
            contents.removeListener("destroyed", finished);
            resolve();
          };
          const timer = setTimeout(
            finished,
            Math.max(1, Math.min(15_000, deadline - Date.now())),
          );
          contents.once("destroyed", finished);
          try {
            ports.dispose();
            if (contents.isDestroyed()) finished();
          } catch (error) {
            clearTimeout(timer);
            contents.removeListener("destroyed", finished);
            reject(error);
          }
        });
      },
    });
  };

  return { snapshot, observeAccount, api: () => (api ??= createApi()) };
}
