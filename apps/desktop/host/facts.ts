import { randomUUID } from "node:crypto";
import path from "node:path";
import type { DesktopFactsBridge, EntryKind } from "../bridge/facts";
import type {
  ComputerDesktopFactsRequest,
  ComputerDesktopFence,
  ComputerDesktopResources,
} from "../bridge/wire";
import { TUNNEL_CLIENT } from "../tunnel-client-contract";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import type { SummaryFenceRecovery } from "../recovery/fence";

// The one place that tells Go what only the desktop knows. Go admits a change of
// the authority, a start, an Agent, a task and an edit from it, and admits none
// before the first push. Every push carries the whole snapshot under one counter,
// and one push is under way at a time, so that Go holds them in their order.

/** What the desktop knows now, without the counter. */
export type DesktopFacts = Omit<ComputerDesktopFactsRequest, "counter">;

export type FactsLink = Pick<DesktopFactsBridge, "push" | "enter" | "leave">;

type Refused = Extract<ProductConfigurationResult, { ok: false }>["error"];

/** A task or an edit Go has entered, until it is left, or why it has not. */
export type Entry =
  | Readonly<{ entered: true; leave: () => Promise<void> }>
  | Readonly<{ entered: false; code: Refused }>;

export type DesktopFactsPorts = Readonly<{
  /** The running core, null where there is none. */
  link: () => FactsLink | null;
  /** Null until everything of the first push is known. */
  measure: () => DesktopFacts | null;
}>;

// A request the pipe could not take is asked again after this long.
const resendMillis = 100;
const pause = () =>
  new Promise<void>((resolve) => setTimeout(resolve, resendMillis));

/** The launch recovery of the execution fence, as Go reads it. */
export function fenceFact(
  recovery: SummaryFenceRecovery | null,
): ComputerDesktopFence | undefined {
  if (recovery === null) return undefined;
  if (recovery.status === "reconciled" || recovery.status === "untouched") {
    return { status: recovery.status };
  }
  return {
    status: recovery.status,
    code: recovery.code,
    ...("held" in recovery ? { held: recovery.held } : {}),
  };
}

/** What Go runs the tunnel client from, in the running app. */
export function resourcesFact(
  app: Readonly<{
    executable: string;
    directory: string;
    /** The private copy of the installed image it runs from, if it does. */
    image: Readonly<{ digest: string }> | undefined;
    home: string;
    temp: string;
    /** A test's own tunnel client, in place of the one the app carries. */
    fixture: string | undefined;
    runtime: string | null | undefined;
  }>,
): ComputerDesktopResources {
  return {
    executable: app.executable,
    directory: app.directory,
    pinned: app.image !== undefined,
    ...(app.image ? { digest: app.image.digest } : {}),
    home: app.home,
    temp: app.temp,
    ...(app.fixture === undefined
      ? {
          client: {
            path: path.join(app.directory, TUNNEL_CLIENT.entry),
            sha256: TUNNEL_CLIENT.sha256,
          },
        }
      : {}),
    ...(app.runtime ? { runtime: app.runtime } : {}),
  };
}

type AppResources = Parameters<typeof resourcesFact>[0];

/** Everything Go is told, or null while a part of the first push is missing. */
export function measureFacts(
  desktop: Readonly<{
    core: Readonly<{ independentSession: boolean }> | null;
    /** The home of the tunnel client, known once the core runs. */
    home: string | null;
    admission: () => Readonly<{
      quitInProgress: boolean;
      installedUpdateAdmission: boolean;
      configurationRequests: number;
    }>;
    agent: () => boolean;
    fence: () => SummaryFenceRecovery | null;
    app: () => Omit<AppResources, "home">;
  }>,
): DesktopFacts | null {
  if (!desktop.core || desktop.home === null) return null;
  const admission = desktop.admission();
  const fence = fenceFact(desktop.fence());
  return {
    quit: admission.quitInProgress,
    update: admission.installedUpdateAdmission,
    agent: desktop.agent(),
    configuring: admission.configurationRequests > 0,
    fresh: desktop.core.independentSession,
    ...(fence ? { fence } : {}),
    resources: resourcesFact({ ...desktop.app(), home: desktop.home }),
  };
}

export function createDesktopFacts(ports: DesktopFactsPorts) {
  let counter = 0n;
  // What Go last answered that it holds, and which core that was.
  let held: Readonly<{ link: FactsLink; text: string }> | null = null;
  // Raised where Go wrote over what it held: a push sent before says nothing.
  let written = 0;
  let pushing = false;
  // Raised by a change that the push under way may not have measured.
  let since = false;
  let current: Promise<boolean> = Promise.resolve(false);

  async function push(): Promise<boolean> {
    try {
      for (;;) {
        since = false;
        const link = ports.link();
        const facts = ports.measure();
        if (!link || !facts) return false;
        const text = JSON.stringify(facts);
        if (held?.link === link && held.text === text) return true;
        const before = written;
        counter += 1n;
        const answer = await link.push({ counter: String(counter), ...facts });
        if (answer === "applied") {
          if (before === written) held = { link, text };
        } else if (answer === "unsent") await pause();
        // Whether Go has them is not known, or it does not take them. It keeps
        // the careful answer or an earlier push; the next change pushes again,
        // and one that came meanwhile does so here.
        else {
          held = null;
          if (!since) return false;
        }
      }
    } finally {
      // In one step with the return: a change after it begins its own push.
      pushing = false;
    }
  }

  /**
   * Something of the facts may have changed. True once Go holds them as they
   * were at this call or later; false where that is not proven.
   */
  function changed(): Promise<boolean> {
    if (pushing) since = true;
    else {
      pushing = true;
      current = push();
    }
    return current;
  }

  /** As `changed`, where Go itself wrote a part of what it holds. */
  function again(): Promise<boolean> {
    written += 1;
    held = null;
    return changed();
  }

  async function leave(link: FactsLink, operation: string): Promise<void> {
    // An entry ends with its core, so only one that still runs is asked.
    while ((await link.leave(operation)) === "unsent" && ports.link() === link)
      await pause();
  }

  /**
   * Begins one task or edit in Go. Go refuses while it is closed, and while it
   * holds tasks off to stop the connector: both read as a change under way.
   */
  async function enter(kind: EntryKind): Promise<Entry> {
    const operation = randomUUID();
    for (;;) {
      const link = ports.link();
      if (!link) return { entered: false, code: "SETTINGS_UNAVAILABLE" };
      const answer = await link.enter(kind, operation);
      switch (answer) {
        case "entered": {
          let left: Promise<void> | undefined;
          return {
            entered: true,
            leave: () => (left ??= leave(link, operation)),
          };
        }
        case "busy":
        case "closed":
          return { entered: false, code: "AUTHORITY_CHANGE_IN_PROGRESS" };
        case "unsent":
          await pause();
          break;
        case "unknown":
          // It may be entered, and nothing will be done under it.
          void leave(link, operation);
          return { entered: false, code: "SETTINGS_UNAVAILABLE" };
        default:
          return { entered: false, code: "SETTINGS_UNAVAILABLE" };
      }
    }
  }

  return Object.freeze({ changed, again, enter });
}

export type DesktopFactsOwner = ReturnType<typeof createDesktopFacts>;
