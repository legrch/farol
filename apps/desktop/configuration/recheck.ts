import type {
  ProductConfigurationCommand,
  ProductConfigurationSnapshot,
  ProductSettings,
  WorkspaceRootIdentity,
} from "../../../src/pkg/product-settings/contract";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import {
  createAutomaticResume,
  type AutomaticResumePorts,
} from "../connector/automatic";
import {
  createQuietConnector,
  type QuietConnectorPorts,
} from "../connector/quiet";
import { askConnectorResumable, type MarkStep } from "../connector/resumption";
import type { DesktopAdmission } from "../host/admission";
import type { ProductConfigurationService } from "./product";

// Farol settles an unknown file outcome itself, as the first step of the
// connector resume: wait until nothing is busy, stop a running connector through
// the confirmed drain and save that, then run the ordinary access check of the
// folder. The saved drained runtime is what is owed, so it outlives the mark and
// the app. The write is never repeated.

export const RECHECK_RETRY_MILLIS = 30_000;
const attemptsPerMark = 2;
// Checks that lost only to another write of the settings cost no attempt.
const freeMoves = 3;

export type MarkRecheckPorts = Omit<QuietConnectorPorts, "configuration"> &
  Pick<
    AutomaticResumePorts,
    "rules" | "startConnector" | "cancelConnectorStart"
  > &
  Readonly<{
    configuration: () => Pick<
      ProductConfigurationService,
      "snapshot" | "recordFolderAccessCheck" | "recordSecureMcpDrained"
    > | null;
    buildId: () => string;
    desktopAdmission: Pick<DesktopAdmission, "closed">;
    measuredRootIdentity: (
      root: string,
    ) => Promise<WorkspaceRootIdentity | null>;
    /** The ordinary command dispatch, without this owner's own observation. */
    command: (
      command: ProductConfigurationCommand,
    ) => Promise<Readonly<{ ok: boolean; error?: string }>>;
    /** Whether the check just asked for may or may not have been recorded. */
    takeUnconfirmedCheck: () => boolean;
    /** Shows what Go has saved. */
    refreshSettings: () => Promise<void>;
    changed: () => void;
    /** Runs `work` once after the retry delay; returns its cancel. */
    later?: (work: () => void) => () => void;
  }>;

type Mark = {
  attempts: number;
  moved: number;
  // The folder of the write, while its undelivered record still names it.
  folder: string | null;
  view: "checking" | "waiting" | "failed" | "stop-unconfirmed";
  // A running connector was stopped for this check, so this session owes it
  // back even where the previous one did not end cleanly.
  restore: boolean;
  // The pending timer; a delay after a failed check is not cut short.
  timer: { cancel: () => void; delay: boolean } | null;
};

// Only a folder already bound to an identity: the check binds no new one. The
// write's folder first, then one that held a check, then one open for writing.
function markedFolder(settings: ProductSettings, written: string | null) {
  const rank = (folder: ProductSettings["computer"]["workspaces"][number]) =>
    (folder.workspaceId === written ? 4 : 0) +
    (folder.accessCheck ? 2 : 0) +
    (folder.access === "write" ? 1 : 0);
  return settings.computer.workspaces
    .filter((folder) => folder.rootIdentity !== undefined)
    .sort((left, right) => rank(right) - rank(left))[0];
}

export function createMarkRecheck(ports: MarkRecheckPorts) {
  const later =
    ports.later ??
    ((work: () => void) => {
      const timer = setTimeout(work, RECHECK_RETRY_MILLIS);
      timer.unref?.();
      return () => clearTimeout(timer);
    });
  let mark: Mark | null = null;
  const quiet = createQuietConnector(ports);
  const automatic = createAutomaticResume({
    rules: ports.rules,
    snapshot: () => ports.configuration()?.snapshot(),
    closed: () => ports.desktopAdmission.closed(),
    verifyWorkspace: (workspaceId) =>
      ports.command({ kind: "computer.verify-workspace", workspaceId }),
    startConnector: ports.startConnector,
    cancelConnectorStart: ports.cancelConnectorStart,
    checkMark,
  });

  function read(): ProductSettings | null {
    const snapshot = ports.configuration()?.snapshot();
    return snapshot?.status === "ready" ? snapshot.settings : null;
  }

  function marked(): ProductSettings | null {
    const settings = read();
    return settings?.setup.computer.outcomeUnknown ? settings : null;
  }

  function show(current: Mark, view: Mark["view"]): void {
    if (current.view === view) return;
    current.view = view;
    ports.changed();
  }

  function pause(current: Mark, delay: boolean): void {
    current.timer?.cancel();
    const cancel = later(() => {
      current.timer = null;
      void automatic.again();
    });
    current.timer = { cancel, delay };
  }

  // Waiting costs no attempt: look again after the delay or the next command.
  function wait(current: Mark): "waiting" {
    pause(current, false);
    show(current, "waiting");
    return "waiting";
  }

  // An unconfirmed stop is never tried again.
  function unconfirmed(current: Mark): "check-failed" {
    show(current, "stop-unconfirmed");
    return "check-failed";
  }

  const busy = (settings: ProductSettings) =>
    automatic.stopping() || quiet.busy(settings);
  const drain = (current: Mark) =>
    quiet.drain(automatic.connector, () => {
      current.restore = true;
    });

  // The last answer is a failure: the folders lose their checks, so the window
  // shows the ordinary access problem and its ordinary check action. Owed until
  // every withdrawal is recorded; the mark stays.
  async function giveUp(current: Mark): Promise<"waiting" | "check-failed"> {
    current.attempts = attemptsPerMark;
    const settings = marked();
    if (!settings || busy(settings)) return wait(current);
    const drained = await drain(current);
    if (drained === "unconfirmed") return unconfirmed(current);
    if (drained !== "done") return wait(current);
    for (const folder of settings.computer.workspaces) {
      const now = marked();
      if (!now || !folder.rootIdentity || !folder.accessCheck) continue;
      const withdrawn = await ports
        .configuration()!
        .recordFolderAccessCheck(
          folder.workspaceId,
          now.computer.generation,
          ports.buildId(),
          folder.rootIdentity,
          false,
        );
      if (!withdrawn.ok) return wait(current);
    }
    show(current, "failed");
    return "check-failed";
  }

  /** The first step of the resume. Null: there is no mark. */
  async function checkMark(): Promise<MarkStep> {
    const first = marked();
    if (!first) {
      // The owner's own check or choice ends a mark, and its timer with it. A
      // connector stopped for Farol's check is given back even so, while the
      // saved runtime still says that it is owed.
      const ended = read() ? mark : null;
      if (!ended) return null;
      ended.timer?.cancel();
      mark = null;
      return { restore: ended.restore };
    }
    const current = (mark ??= {
      attempts: 0,
      moved: 0,
      folder: null,
      view: "checking",
      restore: false,
      timer: null,
    });
    current.folder = first.computer.pendingEdit?.workspaceId ?? current.folder;
    if (current.view === "failed" || current.view === "stop-unconfirmed")
      return "check-failed";
    if (current.timer?.delay) return "check-failed";
    current.timer?.cancel();
    current.timer = null;
    if (ports.desktopAdmission.closed()) return "skipped";
    if (
      ports.connector()?.hasUnresolvedEffect() ||
      connectorRuntimeUncertain(first)
    )
      return unconfirmed(current);
    if (busy(first)) return wait(current);
    if (current.attempts >= attemptsPerMark) return giveUp(current);
    show(current, "checking");
    const folder = markedFolder(first, current.folder);
    if (!folder?.rootIdentity) return giveUp(current);
    // Another directory at the path is the owner's to judge. A device number
    // alone moves at every reboot, and the check's path-bound rule ignores it.
    const measured = await ports
      .measuredRootIdentity(folder.root)
      .catch(() => null);
    if (!measured || measured.inode !== folder.rootIdentity.inode)
      return giveUp(current);
    const settings = marked();
    if (!settings || busy(settings)) return wait(current);
    // A connection that could not be given back is left running. Go answers
    // that, and what was busy is asked again after it has.
    if (ports.connector()?.isRunning()) {
      const returns = await askConnectorResumable(ports.rules, settings).catch(
        () => false,
      );
      const now = marked();
      if (!returns || now?.revision !== settings.revision || busy(now))
        return wait(current);
    }
    const drained = await drain(current);
    if (drained === "unconfirmed") return unconfirmed(current);
    const before = marked();
    if (drained === "busy" || !before || busy(before)) return wait(current);
    current.attempts++;
    const reply =
      drained === "done"
        ? await ports
            .command({
              kind: "computer.verify-workspace",
              workspaceId: folder.workspaceId,
              expectedRevision: before.revision,
              confirms: { rootIdentity: measured },
            })
            .catch(() => ({ ok: false, error: undefined }))
        : { ok: false, error: undefined };
    // A check that may have been recorded is not made a second time: only what
    // Go has saved is read again.
    let settled = reply.ok;
    if (ports.takeUnconfirmedCheck()) {
      await ports.refreshSettings();
      settled ||= !marked();
      if (!settled) {
        show(current, "failed");
        return "check-failed";
      }
    }
    if (settled) {
      mark = null;
      ports.changed();
      return { restore: current.restore };
    }
    if (
      reply.error === "AUTHORITY_CHANGE_IN_PROGRESS" &&
      read()?.revision !== before.revision &&
      current.moved < freeMoves
    ) {
      current.moved++;
      current.attempts--;
    }
    if (current.attempts >= attemptsPerMark) return giveUp(current);
    pause(current, true);
    return "check-failed";
  }

  /** What the window says about a mark, over the present snapshot. */
  function over(
    snapshot: ProductConfigurationSnapshot,
  ): ProductConfigurationSnapshot {
    return snapshot?.status === "ready" &&
      snapshot.settings.setup.computer.outcomeUnknown
      ? { ...snapshot, folderCheck: mark?.view ?? "checking" }
      : snapshot;
  }

  function around<T extends { snapshot: ProductConfigurationSnapshot }>(
    value: unknown,
    run: () => Promise<T>,
  ): Promise<T> {
    return automatic.around(value, run).then((reply) => {
      const shown = over(reply.snapshot);
      return shown === reply.snapshot ? reply : { ...reply, snapshot: shown };
    });
  }

  return Object.freeze({ around, resume: automatic.resume });
}
