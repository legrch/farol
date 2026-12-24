import {
  DesktopAdmission,
  type DesktopPendingWork,
  type DesktopReservation,
  type DesktopWork,
} from "../../apps/desktop/host/admission";
import type { DesktopGoCore } from "../../apps/desktop/core/host";
import {
  createDesktopAuthority,
  type DesktopAuthority,
} from "../../apps/desktop/host/authority";
import {
  createDesktopFacts,
  type DesktopFactsOwner,
  type FactsLink,
} from "../../apps/desktop/host/facts";

/** A Go that takes every push and admits every entry. */
export function openFacts(): DesktopFactsOwner {
  return {
    changed: async () => true,
    again: async () => true,
    enter: async () => ({ entered: true, leave: async () => undefined }),
  };
}

/** The real admission owner over that Go. */
export function openAdmission(
  pending: DesktopPendingWork,
  facts = openFacts(),
  hurry: () => () => void = () => () => undefined,
): DesktopAdmission {
  return new DesktopAdmission(pending, facts, hurry);
}

/** The desktop's authority over a real core, with nothing under way. */
export function coreAuthority(
  host: Pick<DesktopGoCore, "documents" | "facts">,
): DesktopAuthority {
  // Such a core was told once already (`tellCore`), so a push has to be newer.
  const link: FactsLink = {
    push: ({ counter, ...facts }) =>
      host.facts.push({ ...facts, counter: String(BigInt(counter) + 1_000n) }),
    enter: (...entry) => host.facts.enter(...entry),
    leave: (operation) => host.facts.leave(operation),
  };
  return createDesktopAuthority({
    link: () => host.documents,
    facts: createDesktopFacts({
      link: () => link,
      measure: () => ({
        quit: false,
        update: false,
        agent: false,
        configuring: false,
        fresh: true,
      }),
    }),
    agentRunning: () => false,
    warn: () => undefined,
  });
}

/** The one reservation of a scripted Go, held by one kind at a time. */
export class ScriptedReservation {
  private holder: string | null = null;

  current(): string | null {
    return this.holder;
  }

  tryReserve(kind: string): Readonly<{ release: () => void }> | null {
    if (this.holder !== null) return null;
    this.holder = kind;
    let held = true;
    return {
      release: () => {
        if (held) this.holder = null;
        held = false;
      },
    };
  }
}

/** A Go that is asked for no change and grants every hold its reservation admits. */
export function openAuthority(
  reservation = new ScriptedReservation(),
): DesktopAuthority {
  return {
    changing: () => false,
    change: async () => {
      throw new Error("no change of the authority was expected");
    },
    hold: async (kind) => {
      const own =
        kind === "check"
          ? { release: () => undefined }
          : reservation.tryReserve(
              kind === "agent" ? "agent-admission" : "authority-change",
            );
      return own
        ? { held: true, release: async () => own.release() }
        : {
            held: false,
            status: "refused",
            code: "AUTHORITY_CHANGE_IN_PROGRESS",
          };
    },
  };
}

// Keep existing characterization fixtures' controls while running the real
// admission owner. This adapter is test-only; it grants no host authority.
export function admissionFixture<T extends object>(
  fixture: T,
): T & { desktopAdmission: DesktopAdmission } {
  if ("desktopAdmission" in fixture)
    return fixture as T & { desktopAdmission: DesktopAdmission };
  const state = fixture as Record<string, unknown>;
  const admission = openAdmission({
    chatGptReadonlyTask: () => Boolean(state.pendingChatGptReadonlyTask),
    directChatStart: () => Boolean(state.directChatStart),
    chatGptAttachmentTask: () => Boolean(state.pendingChatGptAttachmentTask),
    workspaceEdit: () => Boolean(state.pendingWorkspaceEdit),
    codexAgent: () =>
      (state.codexAgentOperationActive as (() => boolean) | undefined)?.() ??
      false,
    hostCheck: () =>
      Boolean(
        (state.hostCheckClients as Map<unknown, unknown> | undefined)?.size,
      ),
    connectorStart: () => Boolean(state.connectorStartInFlight),
    engineRestart: () => false,
    engineDown: () => false,
  });
  for (const [name, kind] of Object.entries({
    chatGptTaskAdmission: "chatgpt-task",
    connectorTaskAdmission: "connector-task",
    codexHostTaskAdmission: "codex-host-task",
    workspaceMutationAdmission: "workspace-mutation",
  }) as [string, DesktopWork][]) {
    let held: DesktopReservation | null = state[name]
      ? admission.reserveAdmitted(kind)
      : null;
    Object.defineProperty(state, name, {
      configurable: true,
      get: () => admission.occupied(kind),
      set: (value: boolean) => {
        if (value && !admission.occupied(kind))
          held = admission.reserveAdmitted(kind);
        if (!value) {
          held?.release();
          held = null;
        }
      },
    });
  }
  if (state.quitInProgress) admission.beginQuit();
  Object.defineProperty(state, "quitInProgress", {
    configurable: true,
    get: () => admission.quitInProgress,
    set: (value: boolean) => {
      if (value) admission.beginQuit();
    },
  });
  let update = state.installedUpdateAdmission ? admission.enterUpdate() : null;
  Object.defineProperty(state, "installedUpdateAdmission", {
    configurable: true,
    get: () => admission.installedUpdateAdmission,
    set: (value: boolean) => {
      if (value && !update) update = admission.enterUpdate();
      if (!value) {
        update?.release();
        update = null;
      }
    },
  });
  Object.defineProperty(state, "connectorTaskAdmissionPurpose", {
    configurable: true,
    get: () => admission.connectorTaskAdmissionPurpose,
  });
  Object.defineProperty(state, "configurationRequests", {
    configurable: true,
    get: () => admission.configurationRequests,
  });
  return Object.assign(fixture, { desktopAdmission: admission });
}
