import {
  changeAuthority,
  holdAuthority,
  type AuthorityReply,
  type Held,
  type HoldKind,
  type NotHeld,
} from "../../bridge/computer/authority";
import { followGuide } from "../../bridge/computer/guide";
import type { SettingsDocuments } from "../../bridge/computer/settings";
import type {
  FolderGuideAnswer,
  FolderGuideRequest,
  ComputerAuthorityAdd,
  ComputerAuthorityCodex,
  ComputerAuthorityVerify,
  SettingsDocumentChange,
} from "../../bridge/wire";
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import type { DesktopFactsOwner } from "./facts";

// The desktop asks Go for every change of the Computer's authority and for every
// hold that excludes one. Go has the one reservation and the one task of the
// connector: nothing here admits, waits or tries again.

/** The one thing a command changes, as Go's owner of it reads it. */
export type AuthorityEffect =
  | Readonly<{ change: SettingsDocumentChange }>
  | Readonly<{ add: ComputerAuthorityAdd }>
  | Readonly<{ verify: ComputerAuthorityVerify }>
  | Readonly<{ codex: ComputerAuthorityCodex }>;

type DesktopAuthorityPorts = Readonly<{
  link: () => Pick<SettingsDocuments, "ask" | "refresh"> | null;
  facts: Pick<DesktopFactsOwner, "changed">;
  warn: (event: string, detail: string) => void;
}>;

/**
 * A check of a folder is no word of the owner, nor is the record of a check that
 * found no Codex.
 */
const owners = (effect: AuthorityEffect, reply: AuthorityReply): boolean =>
  !("verify" in effect) && reply.answer?.codex?.code === undefined;

/**
 * The owner's change of the settings as the next engine can compare it with what
 * is saved. What a choice of a Codex saves only Go knows, and its program is
 * never run again for that: another Codex ends the Task route, so the choice is
 * compared as an end of it. So is a check of the saved one, whose file may have
 * become another.
 */
function changeOf(effect: AuthorityEffect): SettingsDocumentChange | undefined {
  if ("change" in effect) return effect.change;
  return "codex" in effect
    ? { kind: "clearCodexRoute", now: new Date().toISOString(), input: "{}" }
    : undefined;
}

// What an engine answered as unknown is that engine's own to hold, as its state
// says. Without an answer nobody else knows of the change.
const mayBeOpen = (reply: AuthorityReply): boolean =>
  reply.answer
    ? reply.answer.state.withheld === true
    : reply.status === "unknown";

/** The same change asked again: when it was asked is no part of it. */
const same = (a: SettingsDocumentChange, b: SettingsDocumentChange): boolean =>
  a.kind === b.kind && a.input === b.input;

// These are recovery comparisons only. The desktop never resubmits a guide.
function reductions(request: FolderGuideRequest): SettingsDocumentChange[] {
  const { workspaceId, access, commands, gitHistoryApproved } = request;
  const now = new Date().toISOString();
  const changes: SettingsDocumentChange[] = [];
  if (access === "read")
    changes.push({
      kind: "access",
      now,
      input: JSON.stringify({ workspaceId, access }),
    });
  if (commands === "none")
    changes.push({
      kind: "commands",
      now,
      input: JSON.stringify({ commands }),
    });
  if (gitHistoryApproved === false)
    changes.push({
      kind: "history",
      now,
      input: JSON.stringify({ workspaceId, approved: false }),
    });
  return changes;
}

/** Whether a guide that is done decided anew what an earlier change took away. */
function decides(
  { workspaceId, access, commands, gitHistoryApproved }: FolderGuideRequest,
  { kind, input }: SettingsDocumentChange,
): boolean {
  if (kind === "commands") return commands !== undefined;
  const asked = kind === "access" ? access : gitHistoryApproved;
  return (
    (kind === "access" || kind === "history") &&
    asked !== undefined &&
    (JSON.parse(input) as { workspaceId?: string }).workspaceId === workspaceId
  );
}

/** The steps a guide reaches only once its withdrawals are saved. */
const AFTER_WITHDRAWALS: ReadonlySet<string> = new Set([
  "verify",
  "check",
  "start",
]);

type Guide = Readonly<{
  request: FolderGuideRequest;
  link: object;
  /** What was open before it. */
  earlier: readonly SettingsDocumentChange[];
}>;

export function createDesktopAuthority(ports: DesktopAuthorityPorts) {
  // The changes of this window that Go has not answered yet.
  let asked = 0;
  // The owner's changes that may not be saved: those without an answer, and
  // those that the engine which refused them withholds. The ones asked before
  // his next change that is made end with it, unless Go says that access is
  // still withheld: it does not say of which, so then only the same change ends.
  const open = new Map<SettingsDocumentChange, string | null>();
  // The guides whose answer is still owed, by the engine that runs each. Their
  // withdrawals may be ahead of them, so no other change settles those: only the
  // answer does, however late it is read, or the end of that engine.
  const guides = new Map<string, Guide>();
  const held = (change: SettingsDocumentChange): boolean => {
    const guide = guides.get(open.get(change) ?? "");
    return guide !== undefined && guide.link === ports.link();
  };

  function answered({ operationId, state, step }: FolderGuideAnswer): void {
    const guide = guides.get(operationId);
    if (!guide) return;
    // A changed scope or a failure can still have attempted a withdrawal, whose
    // hold may not be saved either.
    if (
      state === "done" ||
      state === "busy" ||
      (state === "refused" && !step) ||
      AFTER_WITHDRAWALS.has(step ?? "")
    )
      for (const [change, id] of open)
        if (id === operationId) open.delete(change);
    if (state === "done")
      for (const earlier of guide.earlier)
        if (decides(guide.request, earlier)) open.delete(earlier);
    if (state !== "running") guides.delete(operationId);
  }

  async function submit(
    request: FolderGuideRequest,
  ): ReturnType<typeof followGuide> {
    asked += 1;
    try {
      if (!(await ports.facts.changed()))
        return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      const link = ports.link();
      if (!link) return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      const { operationId } = request;
      if (
        guides.has(operationId) ||
        [...open.values()].some((id) => id === operationId)
      )
        return { status: "refused", code: "AUTHORITY_CHANGE_IN_PROGRESS" };
      const earlier = [...open.keys()].filter((change) => !held(change));
      guides.set(operationId, { request, link, earlier });
      // The next engine is told of them even while this one still runs them.
      for (const change of reductions(request)) open.set(change, operationId);
      const reply = await followGuide(link, request);
      if (reply.answer) answered(reply.answer);
      else if (
        reply.unrun ||
        (reply.status === "refused" && reply.code === "SETTINGS_INPUT_INVALID")
      ) {
        guides.delete(operationId);
        for (const [change, id] of open)
          if (id === operationId) open.delete(change);
      }
      return reply;
    } finally {
      asked -= 1;
    }
  }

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
    asked += 1;
    try {
      // Go judges by what it was told, so nothing is asked over older facts.
      if (!(await ports.facts.changed()))
        return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      const before = [...open.keys()].filter((item) => !held(item));
      const reply = await changeAuthority(ports.link(), {
        command: JSON.stringify(command),
        ...effect,
      });
      if (reply.answer) refused(command.kind, reply.answer);
      if (!owners(effect, reply)) return reply;
      const made = changeOf(effect);
      if (reply.status === "done") {
        const withheld = reply.answer?.state.withheld === true;
        for (const earlier of before)
          if (!withheld || (made && same(earlier, made))) open.delete(earlier);
      } else if (made && mayBeOpen(reply)) open.set(made, null);
      return reply;
    } finally {
      asked -= 1;
    }
  }

  /** Work that excludes a change, or why it is not held. */
  async function hold(kind: HoldKind): Promise<Held | NotHeld> {
    const held: Held | NotHeld = (await ports.facts.changed())
      ? await holdAuthority(ports.link(), kind, (release) => void release())
      : { held: false, status: "refused", code: "SETTINGS_UNAVAILABLE" };
    if (!held.held) refused(kind, held);
    return held;
  }

  return Object.freeze({
    change,
    hold,
    guide: Object.freeze({ submit, answered }),
    /** Whether a change this window asked for is still unanswered. */
    changing: () => asked > 0,
    /**
     * The owner's changes that the next engine compares with what is saved: one
     * that is not there may still be missing.
     */
    unanswered: (): readonly SettingsDocumentChange[] => [...open.keys()],
  });
}

export type DesktopAuthority = ReturnType<typeof createDesktopAuthority>;
