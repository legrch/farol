import { randomUUID } from "node:crypto";
import {
  changeAuthority,
  holdAuthority,
  type AuthorityReply,
  type Held,
  type HoldKind,
  type NotHeld,
} from "../../bridge/computer/authority";
import { followGuide } from "../../bridge/computer/guide";
import {
  type SettingsDocuments,
  type PublicationEvidence,
} from "../../bridge/computer/settings";
import {
  maxFrameBytes,
  validate,
  type SettingsOperation,
  type SettingsReceipt,
  type FolderGuideAnswer,
  type FolderGuideRequest,
  type ComputerAuthorityAdd,
  type ComputerAuthorityCodex,
  type ComputerAuthorityVerify,
  type SettingsDocumentChange,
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

const capacity = 32;
const budget = maxFrameBytes / 2;

export function createDesktopAuthority(ports: DesktopAuthorityPorts) {
  // The changes of this window that Go has not answered yet.
  let asked = 0;
  let clock = 0;
  let engine = 0;
  let previous: object | undefined;
  // Count overflows so a publication can clear only the one it carried.
  let overflow = 0;
  const log = new Map<string, SettingsOperation>();

  // A new engine forgets claims. The window remembers them even after settlement.
  const submitted = new Set<string>();
  const origins = new WeakMap<FolderGuideRequest, object>();

  function carry(item: SettingsOperation): void {
    log.set(item.operationId, item);
    if (
      log.size > capacity ||
      Buffer.byteLength(JSON.stringify([...log.values()])) > budget
    ) {
      overflow++;
      const newest = [...log.values()].at(-1)!;
      log.clear();
      if (Buffer.byteLength(JSON.stringify([newest])) <= budget)
        log.set(newest.operationId, newest);
    }
  }

  function sent(
    link: object,
    operationId: string,
    request: Pick<SettingsOperation, "guide" | "change">,
  ) {
    if (previous !== link) {
      previous = link;
      engine++;
    }
    const item = { operationId, engine, sent: ++clock, ...request };
    carry(item);
    return (reply: Omit<SettingsReceipt, "answered">) => {
      if (log.get(operationId)?.sent !== item.sent) return;
      carry({ ...item, receipt: { ...reply, answered: ++clock } });
    };
  }

  // Capture the send before an observation leaves. The first terminal answer
  // fixes its place relative to later decisions, even if a refresh arrives late.
  function observe(link: object, operationId: string) {
    const item = log.get(operationId);
    return (guide: FolderGuideAnswer): void => {
      if (
        !item?.guide ||
        origins.get(item.guide) !== link ||
        guide.operationId !== operationId ||
        (guide.state === "unknown" && !guide.step)
      )
        return;
      const current = log.get(operationId);
      if (current?.sent !== item.sent) return;
      const prior = current.receipt;
      if (
        (prior?.guide && prior.guide.state !== "running") ||
        prior?.unrun ||
        (prior?.status === "refused" && prior.code === "SETTINGS_INPUT_INVALID")
      )
        return;
      carry({
        ...current,
        receipt: { status: guide.status, answered: ++clock, guide },
      });
    };
  }

  function unanswered(): PublicationEvidence {
    const operations = [...log.values()];
    const generation = overflow;
    const body = {
      ...(operations.length ? { operations } : {}),
      ...(overflow ? { withheld: true } : {}),
    };
    return {
      body: validate("SettingsDocumentPublish", body)
        ? body
        : { withheld: true },
      settle: ({ ids, overflow: cleared }) => {
        for (const item of operations) {
          if (
            ids.includes(item.operationId) &&
            log.get(item.operationId) === item
          )
            log.delete(item.operationId);
        }
        if (
          cleared &&
          overflow === generation &&
          operations.every((item) => !log.has(item.operationId))
        )
          overflow = 0;
      },
    };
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
      if (submitted.has(operationId) || log.has(operationId))
        return { status: "refused", code: "AUTHORITY_CHANGE_IN_PROGRESS" };
      submitted.add(operationId);
      origins.set(request, link);
      const record = sent(link, operationId, { guide: request });
      const answered = observe(link, operationId);
      const reply = await followGuide(link, request, answered);
      if (!log.get(operationId)?.receipt)
        record({
          status: reply.status,
          ...(reply.code && { code: reply.code }),
          ...(reply.unrun && { unrun: true }),
        });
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
      const link = ports.link();
      if (!link)
        return {
          status: "refused",
          code: "SETTINGS_UNAVAILABLE",
          unrun: true,
          gone: true,
        };
      const operationId = randomUUID();
      const body = { command: JSON.stringify(command), ...effect };
      const record = sent(link, operationId, { change: body });
      function received(reply: AuthorityReply) {
        const { answer } = reply;
        record({
          status: reply.status,
          ...(reply.code && { code: reply.code }),
          ...(reply.unrun && { unrun: true }),
          ...(answer && { withheld: answer.state?.withheld ?? false }),
          ...(answer?.codex?.code && { codexError: answer.codex.code }),
        });
      }
      const reply = await changeAuthority(link, body, operationId, (answer) =>
        received({ status: answer.status, answer }),
      );
      if (!log.get(operationId)?.receipt) received(reply);
      if (reply.answer) refused(command.kind, reply.answer);
      return reply;
    } finally {
      asked -= 1;
    }
  }

  /** Work that excludes a change, or why it is not held. */
  async function hold(kind: HoldKind): Promise<Held | NotHeld> {
    return (await ports.facts.changed())
      ? holdAuthority(ports.link(), kind, (release) => void release())
      : { held: false, status: "refused", code: "SETTINGS_UNAVAILABLE" };
  }

  return Object.freeze({
    change,
    hold,
    guide: Object.freeze({ submit, observe }),
    /** Whether a change this window asked for is still unanswered. */
    changing: () => asked > 0,
    unanswered,
  });
}

export type DesktopAuthority = ReturnType<typeof createDesktopAuthority>;
