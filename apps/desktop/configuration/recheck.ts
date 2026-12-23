import type {
  ProductConfigurationCommand,
  ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import {
  connectorResumable,
  isOwnVerificationRefresh,
} from "../connector/resumption";
import type { SecureMcpConnectorRuntime } from "../connector/runtime";
import type { DesktopAdmission } from "../host/admission";
import type { AuthorityTransitionReservation } from "../host/transition";
import { classifyWorkspaceRootDrift } from "./drift";
import type { ProductConfigurationService } from "./product";
import type { ConfigurationComputerPorts } from "./computer";

// Farol settles an unknown file outcome itself: it runs the ordinary access
// check of the folder, right after the mark is recorded and once at start when
// a saved mark is found, and once more 30 s after a failure. Only the
// workspace mark is settled. The write is never repeated, and its journal and
// ledger keep the unknown outcome.
//
// The check is the `computer.verify-workspace` command with all of its
// admission. It refuses beside a running connector, so a running one is
// stopped through the confirmed drain first and started again only after a
// passed check, and never after the owner's Stop.

export const RECHECK_RETRY_MILLIS = 30_000;
const attemptsPerMark = 2;

export type MarkRecheckPorts = Readonly<{
  configuration: () => Pick<
    ProductConfigurationService,
    "snapshot" | "recordFolderAccessCheck"
  > | null;
  buildId: () => string;
  desktopAdmission: Pick<
    DesktopAdmission,
    "closed" | "occupied" | "reserveAdmitted"
  >;
  authorityTransitions: Pick<
    AuthorityTransitionReservation,
    "current" | "tryReserve"
  >;
  codexAgentOperationActive: () => boolean;
  connectorStartInFlight: () => Promise<void> | null;
  connector: () => Pick<
    SecureMcpConnectorRuntime,
    "isRunning" | "hasUnresolvedEffect"
  > | null;
  /** The Go core is mandatory: without it nothing is checked or written. */
  coreAvailable: () => boolean;
  measuredRootIdentity: ConfigurationComputerPorts["measuredRootIdentity"];
  /** The ordinary command dispatch, without this owner's own observation. */
  command: (
    command: ProductConfigurationCommand,
  ) => Promise<Readonly<{ ok: boolean }>>;
  /** The confirmed drain of the running connector; throws when unconfirmed. */
  stopConnector: () => Promise<void>;
  startConnector: () => Promise<Readonly<{ ok: boolean }>>;
  changed: () => void;
  /** Runs `work` once after the retry delay; returns its cancel. */
  later?: (work: () => void) => () => void;
}>;

type Mark = {
  attempts: number;
  // The owner's saved grants when the mark was first seen. Other grants are
  // the owner's later choice, which no automatic check may act on.
  readonly grants: string;
  // The folder of the write, while its undelivered record still names it.
  folder: string | null;
  // This check stopped a connector and owes it back after it passes.
  owed: boolean;
  cancelRetry: (() => void) | null;
};

function grants(settings: ProductSettings): string {
  return JSON.stringify([
    settings.computer.commands,
    settings.computer.filePolicy,
    settings.computer.workspaces.map(
      ({ accessCheck: _check, gitMetadata: _metadata, ...folder }) => folder,
    ),
  ]);
}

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
  let running: Promise<boolean> | null = null;
  // Something was recorded while a check ran: look once more after it.
  let again = false;
  // The owner's Stop wins until the owner asks for a connection again.
  let stops = 0;
  let stopped = false;
  // At start, the previous run's connection is owed for as long as its mark
  // lasts, whenever the check can run.
  let launched = false;

  function read(): ProductSettings | null {
    const snapshot = ports.configuration()?.snapshot();
    return snapshot?.status === "ready" ? snapshot.settings : null;
  }

  function marked(): ProductSettings | null {
    const settings = read();
    return settings?.setup.computer.outcomeUnknown ? settings : null;
  }

  function forget(): void {
    mark?.cancelRetry?.();
    mark = null;
    launched = false;
  }

  // Nothing of the profile is running or pending, so a check may start.
  function idle(settings: ProductSettings): boolean {
    return (
      ports.coreAvailable() &&
      !ports.desktopAdmission.closed() &&
      !ports.desktopAdmission.occupied("workspace-mutation") &&
      !ports.desktopAdmission.occupied("connector-task") &&
      ports.connectorStartInFlight() === null &&
      ports.authorityTransitions.current() === null &&
      !ports.codexAgentOperationActive() &&
      !ports.connector()?.hasUnresolvedEffect() &&
      !connectorRuntimeUncertain(settings) &&
      settings.computer.pendingEdit === null
    );
  }

  function exhaust(current: Mark): false {
    current.attempts = attemptsPerMark;
    ports.changed();
    return false;
  }

  // The last answer is a failure: the folders lose their checks, so the window
  // shows the ordinary access problem and its ordinary check action. This only
  // reduces authority, so like every withdrawal it waits for no connector to
  // hold the grant. The mark stays.
  async function giveUp(current: Mark): Promise<boolean> {
    if (ports.connector()?.isRunning()) {
      const drained = await drain();
      if (drained === "busy") return false;
      if (drained === "unconfirmed") return exhaust(current);
    }
    current.attempts = attemptsPerMark;
    for (const { workspaceId, rootIdentity, accessCheck } of marked()?.computer
      .workspaces ?? []) {
      const now = marked();
      if (!now || ports.desktopAdmission.closed()) break;
      if (!rootIdentity || !accessCheck) continue;
      await ports
        .configuration()!
        .recordFolderAccessCheck(
          workspaceId,
          now.computer.generation,
          ports.buildId(),
          rootIdentity,
          false,
        );
    }
    ports.changed();
    return false;
  }

  async function drain(): Promise<"stopped" | "busy" | "unconfirmed"> {
    const transition = ports.authorityTransitions.tryReserve("connector-start");
    if (!transition) return "busy";
    const admission = ports.desktopAdmission.reserveAdmitted("connector-task");
    try {
      const before = stops;
      try {
        await ports.stopConnector();
      } catch {
        return "unconfirmed";
      }
      if (stops === before) return "stopped";
    } finally {
      admission.release();
      transition.release();
    }
    // The owner's Stop met the drain and was refused as busy: it is made now.
    await ports.command({ kind: "connector.stop" });
    return "stopped";
  }

  async function check(): Promise<boolean> {
    const first = marked();
    if (!first) {
      if (read()) forget();
      return false;
    }
    const current = (mark ??= {
      attempts: 0,
      grants: grants(first),
      folder: null,
      owed: false,
      cancelRetry: null,
    });
    current.folder = first.computer.pendingEdit?.workspaceId ?? current.folder;
    if (current.attempts >= attemptsPerMark || current.cancelRetry)
      return false;
    if (!idle(first)) return false;
    if (grants(first) !== current.grants) return giveUp(current);
    const folder = markedFolder(first, current.folder);
    if (!folder?.rootIdentity) return giveUp(current);
    // Another directory at the path is the owner's to judge. A device number
    // alone moves at every reboot, and the check's path-bound rule ignores it.
    const drift = classifyWorkspaceRootDrift(
      folder.rootIdentity,
      await ports.measuredRootIdentity(folder.root),
    );
    if (drift !== "same" && drift !== "device-renumbered")
      return giveUp(current);
    let settings = marked();
    if (!settings || !idle(settings)) return false;
    if (ports.connector()?.isRunning()) {
      // A connection this check could not give back is left running, and the
      // check waits for it.
      if (!connectorResumable(settings)) return false;
      const drained = await drain();
      if (drained === "busy") return false;
      // An unconfirmed stop is never tried again.
      if (drained === "unconfirmed") return exhaust(current);
      current.owed = true;
      settings = marked();
      if (!settings || !idle(settings)) return false;
    }
    current.attempts++;
    const before = structuredClone(settings);
    let passed: boolean;
    try {
      passed = (
        await ports.command({
          kind: "computer.verify-workspace",
          workspaceId: folder.workspaceId,
          expectedRevision: before.revision,
        })
      ).ok;
    } catch {
      passed = false;
    }
    const after = read();
    if (passed && after && !after.setup.computer.outcomeUnknown) {
      const start =
        (current.owed || (launched && connectorResumable(before))) &&
        !stopped &&
        !ports.desktopAdmission.closed() &&
        !ports.connector()?.isRunning() &&
        isOwnVerificationRefresh(
          before,
          after,
          folder.workspaceId,
          ports.buildId(),
        );
      forget();
      const started = start && (await ports.startConnector()).ok;
      ports.changed();
      return started;
    }
    if (current.attempts >= attemptsPerMark) return giveUp(current);
    current.cancelRetry = later(() => {
      current.cancelRetry = null;
      void settle();
    });
    ports.changed();
    return false;
  }

  /**
   * One check at a time. `resumable` says that the previous run left this
   * profile's connection to be resumed. Resolves true when the check started
   * the connector.
   */
  function settle(resumable = false): Promise<boolean> {
    launched ||= resumable;
    if (running) {
      again = true;
      return running;
    }
    running = check()
      .catch(() => false)
      .finally(() => {
        running = null;
        if (again) {
          again = false;
          void settle();
        }
      });
    return running;
  }

  /** Every product command: its intent first, the mark after its reply. */
  function around<T>(value: unknown, run: () => Promise<T>): Promise<T> {
    const kind = (value as { kind?: unknown } | null)?.kind;
    if (kind === "connector.stop") {
      stops++;
      stopped = true;
    } else if (
      kind === "connector.start" ||
      kind === "connector.repair" ||
      kind === "connector.save-and-connect"
    )
      stopped = false;
    const result = run();
    const observe = () => void settle();
    void result.then(observe, observe);
    return result;
  }

  return Object.freeze({ around, settle });
}
