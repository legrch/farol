import {
  changeAuthority,
  holdAuthority,
  type AuthorityLink,
  type AuthorityReply,
  type Held,
  type HoldKind,
  type NotHeld,
} from "../bridge/authority";
import type {
  ComputerAuthorityAdd,
  ComputerAuthorityVerify,
  SettingsDocumentChange,
} from "../bridge/wire";
import type { ProductConfigurationCommand } from "../../../src/pkg/product-settings/contract";
import type { Cell } from "./cell";
import type { DesktopFactsOwner } from "./facts";
import type {
  AuthorityTransitionKind,
  AuthorityTransitionReservation,
} from "./transition";

// The desktop asks Go for every change of the Computer's authority and for every
// hold that excludes one. Go has the one reservation: nothing here admits, waits
// or tries again. While the desktop still starts the connector itself, its own
// reservation is taken first, so that neither passes the other unseen.

type Kind = ProductConfigurationCommand["kind"];

/** The one thing a command changes, as Go's owner of it reads it. */
export type AuthorityEffect =
  | Readonly<{ change: SettingsDocumentChange }>
  | Readonly<{ add: ComputerAuthorityAdd }>
  | Readonly<{ verify: ComputerAuthorityVerify }>;

export type DesktopAuthorityPorts = Readonly<{
  link: () => AuthorityLink | null;
  facts: Pick<DesktopFactsOwner, "changed" | "again">;
  /** The command of this window that changes the authority now. */
  activeKind: Cell<Kind | null>;
  /** Whether a native Agent works now. */
  agentRunning: () => boolean;
  /** The desktop's own start of the connector, and a check or a stop of it. */
  transitions: Pick<AuthorityTransitionReservation, "tryReserve" | "current">;
  connectorTask: () => boolean;
  warn: (event: string, detail: string) => void;
}>;

// The desktop's own reservation for each hold. A check has the connector's task.
const localKind: Readonly<Record<HoldKind, AuthorityTransitionKind | null>> = {
  agent: "agent-admission",
  update: "authority-change",
  scan: "authority-change",
  check: null,
};

export function createDesktopAuthority(ports: DesktopAuthorityPorts) {
  function refused(
    requested: string,
    reply: Readonly<{
      heldBy?: string | undefined;
      running?: string | undefined;
    }>,
  ): void {
    if (reply.heldBy === undefined) return;
    ports.warn(
      "farol.authority-transition-refused",
      JSON.stringify({
        requested,
        heldBy: reply.heldBy,
        activeCommand: reply.running ?? null,
      }),
    );
  }

  /**
   * One command of the owner with the change it is, asked once. The digests of a
   * stop are taken over the command as it was parsed.
   */
  async function change(
    command: ProductConfigurationCommand,
    effect: AuthorityEffect,
  ): Promise<AuthorityReply> {
    const running = ports.activeKind.get();
    const local = ports.transitions.tryReserve("authority-change");
    if (!local) {
      refused(command.kind, {
        heldBy: ports.transitions.current() ?? "authority-change",
        ...(running === null ? {} : { running }),
      });
      return { status: "refused", code: "AUTHORITY_CHANGE_IN_PROGRESS" };
    }
    ports.activeKind.set(command.kind);
    try {
      if (ports.connectorTask())
        return { status: "refused", code: "CONNECTOR_STOP_REQUIRED" };
      // Go judges by what it was told, so nothing is asked over older facts.
      if (!(await ports.facts.changed()))
        return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      const reply = await changeAuthority(ports.link(), {
        command: JSON.stringify(command),
        ...effect,
      });
      if (reply.answer) refused(command.kind, reply.answer);
      return reply;
    } finally {
      ports.activeKind.set(null);
      local.release();
    }
  }

  /** Work that excludes a change, or why it is not held. */
  async function hold(kind: HoldKind): Promise<Held | NotHeld> {
    const own = localKind[kind];
    const local = own === null ? null : ports.transitions.tryReserve(own);
    if (own !== null && !local) {
      const heldBy = ports.transitions.current() ?? "authority-change";
      const held: NotHeld = {
        held: false,
        status: "refused",
        code: "AUTHORITY_CHANGE_IN_PROGRESS",
        heldBy,
      };
      refused(kind, held);
      return held;
    }
    let held: Held | NotHeld | undefined;
    try {
      held = (await ports.facts.changed())
        ? await holdAuthority(ports.link(), kind)
        : { held: false, status: "refused", code: "SETTINGS_UNAVAILABLE" };
    } finally {
      if (!held?.held) local?.release();
    }
    if (!held.held) {
      refused(kind, held);
      return held;
    }
    const { release } = held;
    let ended: Promise<void> | undefined;
    const end = async (): Promise<void> => {
      try {
        if (kind !== "agent") return await release();
        // Go writes what the release says over what was pushed. The Agent may
        // have ended since, so what is true now is pushed after the answer.
        await release(ports.agentRunning());
        await ports.facts.again();
      } finally {
        local?.release();
      }
    };
    return { held: true, release: () => (ended ??= end()) };
  }

  return Object.freeze({ change, hold });
}

export type DesktopAuthority = ReturnType<typeof createDesktopAuthority>;
