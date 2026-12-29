// The one latch of the window's commands: an intention is sent once, and one
// whose answer was lost stays held. What each command does belongs to its owner.
import { browserPresentationAllowed } from "../chat/session/browser";
import {
  fencesNothing,
  supportExportAdmitted,
} from "../command/admission/export";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import {
  overtakenStart,
  STOPPED_BY_OWNER,
} from "../computer/connection/cancel";
import type { Change } from "../kit/change";
import {
  admissionRefusal,
  bindingUnavailable,
  commandOutcomeUnknown,
  displayable,
  fingerprint,
  intentPatch,
  keepsUnconfirmedCancel,
  ordersSetupCheck,
  payloadConflict,
  pendingPatch,
  releasesLatch,
  staleAdmissionRefusal,
} from "./latch";

export type DispatchPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  /** A settled result was published; its answer is given after this. */
  settled: (key: string, result: Intent) => void;
}>;

export type Manner = Readonly<{
  /** The second key of a setup operation. */
  operationId?: string | undefined;
  /**
   * Only shows the embedded page: admitted by what that needs, and its first
   * answer is retained whatever it is.
   */
  presentation?: boolean;
}>;

export type Dispatch = Readonly<{
  send: (
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
    manner?: Manner,
  ) => Promise<Intent>;
  /** Lets the intention be sent again. */
  release: (key: string) => void;
  /** Remembers the Stop that was sent over starts then pending. */
  stopOver: (starts: readonly string[], stop: Promise<Intent>) => void;
}>;

type Retained = Readonly<{
  fingerprint: Promise<string>;
  promise: Promise<Intent>;
}>;

export function createDispatch(ports: DispatchPorts): Dispatch {
  const commands = new Map<string, Retained>();
  // An operation ID belongs to its original Intent even if a remount supplies
  // another label. Retain only the digest and content-free result promise.
  const setupOperations = new Map<string, Retained>();
  // The Stop sent over each start that was then pending, by the start's intent.
  const stops = new Map<string, Promise<Intent>>();
  let setupCheckSequence = 0;

  function send(
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
    { operationId, presentation = false }: Manner = {},
  ): Promise<Intent> {
    const admitted = () =>
      presentation
        ? browserPresentationAllowed(ports.snapshot())
        : fencesNothing(key)
          ? supportExportAdmitted(ports.snapshot())
          : ports.snapshot().status === "current";
    const previous =
      commands.get(key) ??
      (operationId ? setupOperations.get(operationId) : undefined);
    if (previous)
      return Promise.all([previous.fingerprint, fingerprint(payload)])
        .then(
          ([before, after]) =>
            payloadConflict(key, before, after) ?? previous.promise,
        )
        .catch(() => bindingUnavailable(key));
    // The key's result before this command: the pending mark below replaces
    // it, and a refusal must not.
    const earlier = ports.snapshot().intents[key];
    const refusal = admissionRefusal(key, ports.disposed(), admitted());
    if (refusal) {
      const result = keepsUnconfirmedCancel(earlier, refusal);
      ports.patch(intentPatch(ports.snapshot(), key, result));
      return Promise.resolve(result);
    }
    let resolve!: (result: Intent) => void;
    const promise = new Promise<Intent>((done) => {
      resolve = done;
    });
    // The latch is installed synchronously, before notification or any effect.
    const binding = fingerprint(payload);
    const retained = { fingerprint: binding, promise };
    commands.set(key, retained);
    if (operationId) setupOperations.set(operationId, retained);
    ports.patch(
      pendingPatch(
        ports.snapshot(),
        key,
        ordersSetupCheck(key) ? ++setupCheckSequence : null,
      ),
    );
    void (async () => {
      let result: Intent;
      try {
        await binding;
      } catch {
        stops.delete(key);
        result = keepsUnconfirmedCancel(earlier, bindingUnavailable(key));
        if (!presentation) commands.delete(key);
        ports.patch(intentPatch(ports.snapshot(), key, result));
        resolve(result);
        return;
      }
      try {
        if (
          stops.has(key) &&
          key.startsWith("settings:connector.save-and-connect:")
        ) {
          // No setup effect was sent. A later observation could give this old click a new Stop count.
          stops.delete(key);
          result = {
            id: key,
            state: "refused",
            code: STOPPED_BY_OWNER,
            cancelled: true,
          };
        } else {
          result =
            ports.disposed() || !admitted()
              ? staleAdmissionRefusal(key)
              : await run();
        }
      } catch {
        result = commandOutcomeUnknown(key);
      }
      result = keepsUnconfirmedCancel(earlier, displayable(result));
      const stop = stops.get(key);
      stops.delete(key);
      result = await overtakenStart(
        result,
        stop,
        (payload as { resume?: unknown } | null)?.resume === true,
      );
      if (releasesLatch(result, presentation)) commands.delete(key);
      ports.patch(intentPatch(ports.snapshot(), key, result));
      ports.settled(key, result);
      resolve(result);
    })();
    return promise;
  }

  return {
    send,
    release: (key) => {
      commands.delete(key);
    },
    stopOver(starts, stop) {
      for (const start of starts) stops.set(start, stop);
    },
  };
}
