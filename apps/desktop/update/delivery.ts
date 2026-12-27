import { randomUUID } from "node:crypto";
import type { RetainedUpdateManifest } from "../../../src/modules/release/contract/updater";
import {
  BridgeError,
  RequestNotSentError,
  type Client,
} from "../bridge/client.ts";
import {
  validate,
  type Json,
  type Outcome,
  type ReleaseDeliveryFound,
  type ReleaseDeliveryImage,
  type ReleaseDeliveryPrepare,
  type ReleaseDeliveryRetained,
  type ReleaseDeliverySettle,
  type ReleaseDeliverySettled,
  type ReleaseDeliveryStaged,
  type ReleaseDeliveryState,
  type ReleaseDeliveryDispatchIntent,
  type ReleaseDeliveryRecordSpawn,
  type ReleaseDeliveryWithdrawRefusal,
  type ReleaseDeliveryUnprepare,
  type ReleaseDeliverySweep,
  type ReleaseDeliverySwept,
} from "../bridge/wire.ts";

// How long Go may hold one wait, and how much longer the client waits for it.
const WAIT_MS = 10_000;
const REPLY_MS = 20_000;
// A request refused for want of room ran nothing, and a wait changes nothing, so
// both are sent again. begin gives up; a wait does once Go refuses it for good; a
// cancel never does.
const ATTEMPTS = 5;
const RETRY_MS = 50;

type Core = Pick<Client, "request">;

/** A step that did not succeed. `unknown`: what is on disk was not established. */
export type DeliveryFailure = Readonly<{
  ok: false;
  code: string;
  unknown: boolean;
  reason?: string;
  retryAt?: number;
}>;
type Delivered<T> = Readonly<{ ok: true; value: T }> | DeliveryFailure;

export type DeliveryProgress = (
  progress:
    | Readonly<{ stage: "transferring"; receivedBytes: number }>
    | Readonly<{ stage: "verifying" }>,
) => void;

/** A kept archive; one without an id lies in the update root itself. */
export type KeptArchive = Readonly<{
  handle: string;
  downloadId?: string | undefined;
  manifest: RetainedUpdateManifest;
}>;

const pause = (attempt: number) =>
  new Promise((resolve) => setTimeout(resolve, RETRY_MS * attempt));

/**
 * Go's owner of an update from its release to the offer to restart. The desktop
 * says what to do and where the tools of the running application are; Go does it,
 * one piece of work after another. A core that is gone throws: what it left is
 * judged by the core of the next start.
 */
export class UpdateDelivery {
  constructor(
    private core: Core,
    private readonly root: string,
    private readonly image: () => Promise<ReleaseDeliveryImage>,
  ) {}

  /** The core that replaced a lost one takes the work from here on. */
  over(core: Core): void {
    this.core = core;
  }

  /** Gives up what is on the network, for good. A package is judged to its end. */
  cancel(): void {
    // A core that cannot be told is gone, and its work with it.
    void cancelled(this.core).catch(() => undefined);
  }

  /** Ends the sweep under way and every later one. True only when the core says
   * that none runs: one that does not answer may still be removing. */
  async endSweep(): Promise<boolean> {
    try {
      const outcome = await once(this.core, "release.delivery.cancel", {
        kind: "sweep",
      });
      return outcome?.status === "ok";
    } catch {
      return false;
    }
  }

  async find(
    installed: Readonly<{ version: string; buildVersion: string }>,
    channel: "stable" | "owner-beta",
  ): Promise<Delivered<{ manifest: Json; notes?: string } | null>> {
    const found = await this.run<ReleaseDeliveryFound>("find", {
      version: installed.version,
      buildVersion: installed.buildVersion,
      channel,
    });
    if (!found.ok) return found;
    const { manifest, notes } = found.value;
    return {
      ok: true,
      value:
        manifest === undefined
          ? null
          : { manifest, ...(notes ? { notes } : {}) },
    };
  }

  async download(
    buildId: string,
    progress?: DeliveryProgress,
  ): Promise<Delivered<ReleaseDeliveryStaged>> {
    const image = await this.captured();
    return image.ok
      ? this.run("download", { buildId, image: image.value }, progress)
      : image;
  }

  /** Offers the package that download returned. */
  retain(handle: string): Promise<Delivered<ReleaseDeliveryRetained>> {
    return this.run("retain", { handle });
  }

  /** Unpacks a kept archive again and judges it. Prepare consumes it, or discard releases it. */
  async verify(archive: KeptArchive): Promise<Delivered<unknown>> {
    const image = await this.captured();
    return image.ok
      ? this.run("verify", { ...kept(archive), image: image.value })
      : image;
  }

  discard(handle: string): Promise<Delivered<unknown>> {
    return this.run("discard", { handle });
  }

  reclaim(archive: KeptArchive): Promise<Delivered<unknown>> {
    return this.run("reclaim", kept(archive));
  }

  prepare(
    asked: ReleaseDeliveryPrepare,
  ): Promise<Delivered<ReleaseDeliveryRetained>> {
    return this.run("prepare", { ...asked });
  }

  dispatchIntent(
    asked: ReleaseDeliveryDispatchIntent,
  ): Promise<Delivered<ReleaseDeliveryRetained>> {
    return this.run("dispatchIntent", { ...asked });
  }

  recordSpawn(
    asked: ReleaseDeliveryRecordSpawn,
  ): Promise<Delivered<ReleaseDeliveryRetained>> {
    return this.run("recordSpawn", { ...asked });
  }

  withdrawRefusal(
    asked: ReleaseDeliveryWithdrawRefusal,
  ): Promise<Delivered<ReleaseDeliveryRetained>> {
    return this.run("withdrawRefusal", { ...asked });
  }

  /** Withdraws an exact preparation before launch. */
  unprepare(
    asked: ReleaseDeliveryUnprepare,
  ): Promise<Delivered<ReleaseDeliveryRetained>> {
    return this.run("unprepare", { ...asked });
  }

  /** Ends what an earlier process left of an update, first of all after a start,
   * and says what is there. Only the one owner of the profile asks for it. */
  settle(
    asked: ReleaseDeliverySettle,
  ): Promise<Delivered<ReleaseDeliverySettled>> {
    return this.run("settle", { ...asked } as unknown as Json);
  }

  /** Removes at most one application image that nothing needs any more. It runs
   * beside the other work. */
  sweep(asked: ReleaseDeliverySweep): Promise<Delivered<ReleaseDeliverySwept>> {
    return this.run("sweep", { ...asked });
  }

  /** Without the tools that judge a package nothing is asked of Go. */
  private async captured(): Promise<Delivered<Json>> {
    try {
      return { ok: true, value: (await this.image()) as unknown as Json };
    } catch {
      return {
        ok: false,
        code: "UPDATE_PACKAGE_MISMATCH",
        unknown: false,
        reason: "verification",
      };
    }
  }

  private async run<T>(
    kind: keyof typeof results,
    body: Json,
    progress?: DeliveryProgress,
  ): Promise<Delivered<T>> {
    const { core } = this;
    const begun = await this.begin(core, kind, body);
    if (typeof begun !== "string") return begun;
    let stage: string | undefined;
    for (;;) {
      const state = await this.wait(core, begun);
      if (state.state === "failed")
        return {
          ok: false,
          code: state.code ?? "UPDATE_STAGING_OUTCOME_UNKNOWN",
          unknown: state.unknown !== false || state.code === undefined,
          ...(state.reason ? { reason: state.reason } : {}),
          ...(state.retryAt ? { retryAt: Number(state.retryAt) } : {}),
        };
      if (state.state === "done") {
        if (!validate(results[kind], state.result)) throw unanswered();
        return { ok: true, value: state.result as T };
      }
      if (state.stage === "transferring")
        progress?.({
          stage: "transferring",
          receivedBytes: Number(state.receivedBytes ?? 0),
        });
      else if (state.stage === "verifying" && stage !== "verifying")
        progress?.({ stage: "verifying" });
      stage = state.stage;
    }
  }

  private async begin(
    core: Core,
    kind: keyof typeof results,
    body: Json,
  ): Promise<string | DeliveryFailure> {
    const outcome = await once(core, "release.delivery.begin", {
      kind,
      root: this.root,
      body,
    }).catch((error: unknown) => {
      if (kind === "verify" && error instanceof RequestNotSentError)
        return null;
      throw error;
    });
    // Only a refusal before Go starts Verify can release the admission.
    // Backpressure on wait says nothing about the extraction already begun.
    if (
      kind === "verify" &&
      (outcome === null ||
        (outcome.status === "refused" &&
          (outcome.code === "update_delivery_busy" ||
            outcome.code === "update_delivery_unavailable")))
    )
      return {
        ok: false,
        code: "UPDATE_PREPARE_FAILED",
        unknown: false,
        reason: "not_started",
      };
    if (
      outcome?.status !== "ok" ||
      !validate("ReleaseDeliveryBegun", outcome.data)
    )
      throw unanswered();
    return (outcome.data as { work: string }).work;
  }

  private async wait(core: Core, work: string): Promise<ReleaseDeliveryState> {
    for (let refused = 0; ;) {
      let outcome: Outcome | null;
      try {
        outcome = await sent(core, "release.delivery.wait", {
          work,
          deadlineMillis: String(Date.now() + WAIT_MS),
        });
      } catch (error) {
        // An answer that is late, after this Mac slept, is asked for again.
        if (!late(error)) throw error;
        outcome = null;
      }
      if (
        outcome?.status === "ok" &&
        validate("ReleaseDeliveryState", outcome.data)
      )
        return outcome.data as unknown as ReleaseDeliveryState;
      // A deadline that passed on its way is refused, and nothing else is.
      if (outcome !== null && ++refused >= ATTEMPTS) throw unanswered();
      await pause(1 + refused);
    }
  }
}

const results = {
  find: "ReleaseDeliveryFound",
  download: "ReleaseDeliveryStaged",
  retain: "ReleaseDeliveryRetained",
  verify: "Empty",
  discard: "Empty",
  reclaim: "Empty",
  prepare: "ReleaseDeliveryRetained",
  dispatchIntent: "ReleaseDeliveryRetained",
  recordSpawn: "ReleaseDeliveryRetained",
  withdrawRefusal: "ReleaseDeliveryRetained",
  unprepare: "ReleaseDeliveryRetained",
  settle: "ReleaseDeliverySettled",
  sweep: "ReleaseDeliverySwept",
} as const;

const kept = ({ handle, downloadId, manifest }: KeptArchive) => ({
  handle,
  ...(downloadId === undefined ? {} : { downloadId }),
  manifest: manifest as unknown as Json,
});

const unanswered = () => new BridgeError("unknown", "invalid_response");

/** An effect that runs at most once; null when Go never had room for it. */
async function once(core: Core, method: string, body: Json) {
  const operationId = randomUUID();
  for (let attempt = 1; ; attempt++) {
    const outcome = await sent(core, method, body, { operationId });
    if (outcome !== null || attempt >= ATTEMPTS) return outcome;
    await pause(attempt);
  }
}

/**
 * Asks until the core answered or is gone: a Quit waits for the download, and to
 * cancel twice is to cancel once. The pauses keep no process alive.
 */
async function cancelled(core: Core): Promise<void> {
  for (let attempt = 1; ; attempt++) {
    try {
      const operationId = randomUUID();
      if (await sent(core, "release.delivery.cancel", {}, { operationId }))
        return;
    } catch (error) {
      if (!late(error)) throw error;
    }
    await new Promise<void>((resolve) => {
      setTimeout(resolve, RETRY_MS * Math.min(attempt, ATTEMPTS)).unref();
    });
  }
}

/** Whether only the answer is missing: the core may still be there. */
const late = (error: unknown) =>
  error instanceof BridgeError &&
  error.state === "unknown" &&
  error.code === "response_timeout";

/** Null for a request that was refused for want of room: it did not run. */
async function sent(
  core: Core,
  method: string,
  body: Json,
  options: Readonly<{ operationId?: string }> = {},
): Promise<Outcome | null> {
  try {
    const outcome = await core.request(method, body, {
      ...options,
      timeoutMs: REPLY_MS,
    });
    return outcome.status === "unavailable" &&
      outcome.code === "handler_backpressure"
      ? null
      : outcome;
  } catch (error) {
    if (error instanceof RequestNotSentError && error.code === "backpressure")
      return null;
    throw error;
  }
}
