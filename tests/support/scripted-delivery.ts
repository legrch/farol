import { createHash, randomBytes } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import type { Client } from "../../apps/desktop/bridge/client";
import type { Outcome } from "../../apps/desktop/bridge/wire";
import { installedSlotBindingBytes } from "../../src/modules/release/infra/native/binding";
import { manifestTarget } from "../../apps/desktop/update/identity";
import { cleanupMarkerFor } from "../../apps/desktop/update/intent";
import { captureInstalledProcessStart } from "../../src/modules/release/infra/native/helper";
import {
  packageMatchesRelease,
  type PackageIdentity,
} from "./package-identity";
import type {
  ReleaseManifest,
  RetainedReleaseManifest,
} from "../../src/modules/release/domain/github";

type Fields = Readonly<Record<string, unknown>>;
type Refused = Readonly<{ ok: false; code: string; retryAt?: number }>;
type Lost = Readonly<{
  ok: false;
  kind: string;
  certainty: "known" | "unknown";
  reason?: string;
}>;

/** How the network and the packages of one test behave. A throw is an outcome that nobody knows. */
export type DeliveryScript = Readonly<{
  find(): Promise<
    | Readonly<{
        ok: true;
        value: Readonly<{ manifest: ReleaseManifest; notes?: string }> | null;
      }>
    | Refused
  >;
  /** From the request to the judged package. */
  download(
    manifest: ReleaseManifest,
    progress: Readonly<{
      received(bytes: number): void;
      /** Resolves once the record says that a package is judged. A success
       * says so by itself; only a lost verifier needs this. */
      verifying(): Promise<void>;
    }>,
  ): Promise<Readonly<{ ok: true; value: { handle: string } }> | Refused>;
  verify(
    handle: string,
    manifest: RetainedReleaseManifest,
  ): Promise<
    | Readonly<{
        ok: true;
        value: { identity: PackageIdentity; stagedAppPath: string };
      }>
    | Lost
  >;
  place?(from: string, to: string): Promise<void>;
  /** Removes the unpacked package; a throw leaves it there. */
  discard(handle: string): Promise<unknown>;
  reclaim(
    handle: string,
    manifest: RetainedReleaseManifest,
  ): Promise<Readonly<{ ok: true }> | Lost>;
  cancel(): void;
  /** The sweep under way has to end; false is that it still runs. */
  endSweep?(): Promise<boolean | undefined>;
  /** Whether the answer that a sweep began is lost. */
  loseSweep?(): boolean | undefined;
  /** What the cleanup of a start says; undefined is a whole one that kept nothing. */
  cleanup?(): Promise<Fields | undefined>;
  /** What a sweep of the images says; undefined is that nothing is there. */
  sweep?(asked: Fields): Promise<Fields | undefined>;
  /** The code of a download that stays with its record. */
  reconcile?(): Promise<string | undefined>;
  /** The installer helper that the engine starts: what it did, told through the
   * launch it was given. A throw is a helper of which nothing more is known. */
  helper?(
    request: ScriptedRequest,
    launch: ScriptedLaunch,
  ): Promise<HelperLaunch>;
}>;

// The records as Go writes them.
type Build = Readonly<{ digest: string; version: string; buildId: string }>;
type Operation = Readonly<{
  operationId: string;
  source: Build;
  target: Build;
}>;
type StageIdentity = Readonly<{
  dev: string;
  ino: string;
  birthtimeNs: string;
}>;
type Intent = Readonly<{
  schema: "farol.update-download-intent/1";
  buildId: string;
  archiveSha256: string;
  download: {
    phase: "downloading" | "verifying";
    id: string;
    producer: Readonly<{ pid: number; processStart: string }>;
    identity?: StageIdentity;
  };
}>;
const stageIdentityOf = (
  stat: Readonly<{ dev: bigint; ino: bigint; birthtimeNs: bigint }>,
): StageIdentity => ({
  dev: String(stat.dev),
  ino: String(stat.ino),
  birthtimeNs: String(stat.birthtimeNs),
});
const failureCode = (code: string) => `UPDATE_${code.toUpperCase()}`;

/** The request that the engine gives to its helper. */
function applyRequest(input: {
  installLocation: "shared" | "legacy";
  operationId: string;
  stagedIdentity: StageIdentity;
  source: Build;
  target: Build;
  quitApply: boolean;
  ownPid: number;
  processStart: string;
  presentation?: "sidecar-only";
}) {
  const { stagedIdentity: staged, source, target, quitApply } = input;
  return {
    action: "apply" as const,
    installLocation: input.installLocation,
    operationId: input.operationId,
    stagedIdentity: {
      device: staged.dev,
      inode: staged.ino,
      birthtimeNs: staged.birthtimeNs,
    },
    source,
    target,
    drain: {
      status: "reconciled" as const,
      acceptedSource: source.buildId,
      acceptedTarget: target.buildId,
    },
    pid: input.ownPid,
    processStart: input.processStart,
    waitSeconds: 120,
    relaunch: !quitApply,
    ...(!quitApply && input.presentation
      ? { relaunchPresentation: input.presentation }
      : {}),
  };
}

export type ScriptedRequest = ReturnType<typeof applyRequest>;
/** How a scripted helper answered and how its process ended. */
type HelperLaunch =
  | Readonly<{
      status: "ready" | "continued" | "terminal";
      operation: HelperOperation;
    }>
  | Readonly<{
      status: "not_started" | "refused" | "outcome_unknown";
      reason: string;
      operation: HelperOperation;
    }>;
type HelperOperation = Readonly<{
  pid: number | null;
  completion: Promise<
    Readonly<{
      code: number | null;
      signal: NodeJS.Signals | null;
      terminal: Readonly<{ phase: string; error: string | null }> | null;
      protocolError: string | null;
    }>
  >;
}>;

export type ScriptedLaunch = Readonly<{
  /** The private image whose engine becomes the helper. */
  image: Readonly<{ app: string; digest: string }>;
  /** Writes the spawned child into the record, first without its start. */
  recordSpawn(child: Readonly<{ pid: number | null }>): Promise<void>;
  /** Refuses the request once the record is another or the time is over. */
  beforeRequest(): Promise<void>;
  deadlineAt: number;
}>;

class Failed extends Error {
  constructor(
    code: string,
    readonly unknown: boolean,
    readonly more: Fields = {},
  ) {
    super(code);
  }
}
const uncertain = (code = "UPDATE_STAGING_OUTCOME_UNKNOWN") =>
  new Failed(code, true);

/**
 * The engine's side of `release.delivery.*` for one lifetime, in the order and
 * with the records of apps/engine/modules/release/app/services/delivery. What is
 * asked of the network, of a package or of a leftover is the script's. It proves
 * nothing about Go: the rules themselves are tested there.
 */
export function scriptedDelivery(root: string, script: DeliveryScript) {
  const works: { kind: string; body: Fields }[] = [];
  let found: Readonly<{ manifest: ReleaseManifest; notes?: string }> | null;
  found = null;
  let opened: { handle: string; downloadId?: string; app?: string } | null =
    null;
  const file = (name: string) => path.join(root, name);
  const pending = file("download-pending.json");
  const write = (name: string, value: unknown) =>
    fs.writeFile(name, `${JSON.stringify(value)}\n`, { mode: 0o600 });
  const digestOf = async (name: string) =>
    createHash("sha256")
      .update(await fs.readFile(name))
      .digest("hex");
  const present = (name: string) =>
    fs.lstat(name).then(
      () => true,
      () => false,
    );

  const discard = async () => {
    const { handle } = opened!;
    opened = null;
    try {
      await script.discard(handle);
    } catch {
      await write(
        file("package-cleanup-pending.json"),
        cleanupMarkerFor(handle),
      );
      throw uncertain();
    }
  };
  // The rules of a settlement are Go's and are tested there with the whole table of
  // tests/fixtures/update-settle-table.json. Here are only the answers that a later
  // start of these tests goes on from; what a helper left of a restart, or an old
  // restore, is unknown to it and is never guessed.
  let cleaned: Fields | undefined;
  const cleanup = async () => {
    const said = await script.cleanup?.();
    return (
      said ?? { complete: await present(root), incomplete: false, kept: 0 }
    );
  };
  // Each caller names what it takes from a record that this file wrote.
  const record = async (name: string): Promise<Record<string, any> | null> => {
    if (!(await present(file(name)))) return null;
    let read: unknown;
    try {
      read = JSON.parse(await fs.readFile(file(name), "utf8"));
    } catch {
      read = null;
    }
    if (read === null) throw uncertain("UPDATE_RECORD_INVALID");
    return read as Record<string, any>;
  };
  const reconcile = async () => {
    const stays = await script.reconcile?.();
    if (stays) throw uncertain(stays);
    const intent = (await record("download-pending.json")) as Intent;
    await fs.rm(file(`download-${intent.download.id}`), {
      recursive: true,
      force: true,
    });
    await write(file("last-interrupted-download.json"), {
      schema: "farol.interrupted-download/1",
      intent,
      outcome: "producer-ended-stage-removed",
      observedAt: new Date().toISOString(),
    });
    await fs.unlink(pending);
  };
  // Go gives a prepared copy up only as the one that its record names, for the
  // unchanged source. Never infer its owner from the name of a directory.
  const unprepare = async (kept: Record<string, any>, body: Fields) => {
    const op = kept.preparation as Operation;
    const refused = () => uncertain("UPDATE_PREPARATION_UNRECONCILED");
    if (!/^[a-f0-9]{32}$/u.test(op.operationId)) throw refused();
    const directory = file(op.operationId);
    const staged = path.join(directory, "staged.app");
    const binding = path.join(directory, "slot-binding.json");
    const image = body.slot === "/Applications/Farol.app" ? "shared" : "legacy";
    const target = manifestTarget(kept.manifest);
    const source = body.source as Fields;
    if (
      !source.digest ||
      op.source.digest !== source.digest ||
      op.source.version !== body.version ||
      op.source.buildId !== body.buildId ||
      op.target.digest !== target.digest ||
      op.target.version !== target.version ||
      op.target.buildId !== target.buildId ||
      !(await fs.readFile(binding).catch(() => Buffer.alloc(0))).equals(
        installedSlotBindingBytes(op, image),
      )
    )
      throw refused();
    if (await present(staged)) {
      if (
        JSON.stringify(
          stageIdentityOf(await fs.lstat(staged, { bigint: true })),
        ) !== JSON.stringify(kept.stagedIdentity) ||
        (await fs.readdir(directory)).length !== 2
      )
        throw refused();
      await fs.rm(staged, { recursive: true });
    }
    const { preparation: _, stagedIdentity: __, ...offered } = kept;
    await write(file("ready.json"), offered);
    return offered;
  };
  const settle = async (body: Fields) => {
    cleaned ??= await cleanup();
    if (await present(file("restore-pending.json")))
      throw uncertain("UPDATE_RESTORE_OUTCOME_UNKNOWN");
    const last = await record("last-update.json");
    let kept = await record("ready.json");
    if (kept && kept.operation === undefined)
      throw uncertain("UPDATE_RECOVERY_UNAVAILABLE");
    if (kept && kept.operation !== null)
      throw uncertain("UPDATE_HELPER_EXIT_UNCONFIRMED");
    if (kept && !body.source) return { outcome: "source" };
    if (kept?.preparation) kept = await unprepare(kept, body);
    const marker = await record("package-cleanup-pending.json");
    if (marker) {
      const { handle, operationRoot } = marker;
      if (
        cleaned.complete !== true ||
        !handle.startsWith(`${root}/`) ||
        (operationRoot &&
          (await present(path.join(operationRoot, "staged.app"))))
      )
        throw uncertain();
      await fs.unlink(file("package-cleanup-pending.json"));
    }
    if (!kept) {
      const interrupted = await present(pending);
      if (interrupted) await reconcile();
      return {
        outcome: interrupted && !marker ? "interrupted" : "idle",
        // An update that was given up is not brought in again by itself.
        ...(last?.phase === "rolled_back"
          ? { declinedBuildId: last.manifest.buildId }
          : {}),
      };
    }
    if (!(body.source as Fields).digest)
      throw uncertain("UPDATE_SOURCE_IDENTITY_UNCONFIRMED");
    if (cleaned.complete !== true)
      throw uncertain("UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED");
    const intent = await record("download-pending.json");
    if (
      intent &&
      (intent.buildId !== kept.manifest.buildId ||
        intent.archiveSha256 !== kept.manifest.archiveSha256 ||
        intent.download?.id !== kept.downloadId)
    )
      throw uncertain();
    const judged = await script.verify(kept.handle, kept.manifest);
    if (!judged.ok)
      throw uncertain(
        judged.certainty === "unknown"
          ? undefined
          : judged.reason === "stage_capacity"
            ? "UPDATE_VERIFICATION_RECOVERY_REQUIRED"
            : "UPDATE_RETAINED_PACKAGE_INVALID",
      );
    if (!packageMatchesRelease(judged.value.identity, kept.manifest))
      throw uncertain("UPDATE_RETAINED_PACKAGE_INVALID");
    opened = { handle: kept.handle };
    await discard();
    if (intent) await fs.unlink(pending);
    return {
      outcome: "ready",
      handle: kept.handle,
      ...(kept.downloadId ? { downloadId: kept.downloadId } : {}),
      record: await digestOf(file("ready.json")),
      manifest: kept.manifest,
      ...(kept.notes ? { notes: kept.notes } : {}),
    };
  };
  const does: Record<string, (body: Fields, tell: Tell) => Promise<unknown>> = {
    find: async () => {
      found = null;
      const answer = await script.find();
      if (!answer.ok) throw refusal(answer);
      found = answer.value;
      return found ?? {};
    },
    download: async (body, tell) => {
      if (!found || found.manifest.buildId !== body.buildId)
        throw new Failed("UPDATE_CANDIDATE_MISSING", false);
      if (opened) throw new Failed("UPDATE_PACKAGE_MISMATCH", false);
      if (await present(pending)) throw uncertain();
      const { manifest } = found;
      const downloadId = randomBytes(16).toString("hex");
      const folder = file(`download-${downloadId}`);
      const stage: Intent["download"] = {
        phase: "downloading",
        id: downloadId,
        producer: { pid: process.pid, processStart: "fixture-start" },
      };
      const intent: Intent = {
        schema: "farol.update-download-intent/1",
        buildId: manifest.buildId,
        archiveSha256: manifest.archiveSha256,
        download: stage,
      };
      await fs.mkdir(root, { recursive: true, mode: 0o700 });
      await write(pending, intent);
      await fs.mkdir(folder, { mode: 0o700 });
      stage.identity = stageIdentityOf(
        await fs.lstat(folder, { bigint: true }),
      );
      await write(pending, intent);
      // Go says so in the record before it judges a package, and once.
      const verifying = async () => {
        if (stage.phase === "verifying") return;
        stage.phase = "verifying";
        await write(pending, intent);
        tell({ stage: "verifying" });
      };
      let answer: Awaited<ReturnType<DeliveryScript["download"]>>;
      try {
        answer = await script.download(manifest, {
          received: (bytes) =>
            tell({ stage: "transferring", receivedBytes: String(bytes) }),
          verifying,
        });
        if (answer.ok) await verifying();
      } catch {
        throw uncertain();
      }
      if (!answer.ok) {
        await fs.rm(folder, { recursive: true });
        await fs.unlink(pending);
        throw refusal(answer);
      }
      opened = { handle: answer.value.handle, downloadId };
      return opened;
    },
    retain: async (body) => {
      if (!found || !opened?.downloadId || opened.handle !== body.handle)
        throw uncertain();
      const { handle, downloadId } = opened;
      await write(file("ready.json"), {
        schema: "farol.ready-update/1",
        handle,
        ...found,
        operation: null,
        downloadId,
      });
      await discard();
      await fs.unlink(pending);
      return { record: await digestOf(file("ready.json")) };
    },
    verify: async (body) => {
      if (opened) throw new Failed("UPDATE_PACKAGE_MISMATCH", false);
      const handle = body.handle as string;
      const manifest = body.manifest as unknown as RetainedReleaseManifest;
      const judged = await script.verify(handle, manifest);
      if (!judged.ok) throw lost(judged);
      if (!packageMatchesRelease(judged.value.identity, manifest))
        throw new Failed("UPDATE_PACKAGE_MISMATCH", false);
      opened = { handle, app: judged.value.stagedAppPath };
      return {};
    },
    discard: async (body) => {
      if (opened?.handle === body.handle) await discard();
      return {};
    },
    reclaim: async (body) => {
      const given = await script.reclaim(
        body.handle as string,
        body.manifest as unknown as RetainedReleaseManifest,
      );
      if (!given.ok) throw lost(given);
      return {};
    },
    sweep: async (body) =>
      (await script.sweep?.(body)) ?? { more: false, digest: false, kept: [] },
    prepare: async (body) => {
      if (!opened?.app) throw uncertain();
      const result = await scriptPreparation(
        file("ready.json"),
        body,
        opened.handle,
        opened.app,
        script.place,
      );
      await discard();
      return result;
    },
    launch: (body) => scriptLaunch(root, body, script.helper),
    unprepare: async (body) => {
      const fileName = file("ready.json");
      const ready = JSON.parse(await fs.readFile(fileName, "utf8"));
      if (
        (await digestOf(fileName)) !== body.record ||
        ready.preparation?.operationId !== body.operationId ||
        ready.operation !== null ||
        !/^[a-f0-9]{32}$/u.test(ready.preparation.operationId)
      )
        throw uncertain();
      await fs.rm(
        path.join(root, ready.preparation.operationId, "staged.app"),
        {
          recursive: true,
          force: true,
        },
      );
      delete ready.preparation;
      delete ready.stagedIdentity;
      await write(fileName, ready);
      return { record: await digestOf(fileName) };
    },
    settle: (body) => settle(body),
  };

  // Go runs one work after another, and a sweep beside them. A wait answers with
  // the next news of its own work.
  type Line = { news: Fields[]; arrived: () => void };
  const lines = new Map<string, Line>();
  const begin = ({ kind, body }: Fields) => {
    works.push({ kind: kind as string, body: body as Fields });
    const work = kind === "sweep" ? "sweep" : "work";
    const line: Line = { news: [], arrived: () => {} };
    lines.set(work, line);
    const tell = (state: Fields) => {
      line.news.push(state);
      line.arrived();
    };
    void does[kind as string]!(body as Fields, (state) =>
      tell({ state: "running", ...state }),
    ).then(
      (result) => tell({ state: "done", result: result as Fields }),
      (error: unknown) => {
        const failed = error instanceof Failed ? error : uncertain();
        tell({
          state: "failed",
          code: failed.message,
          unknown: failed.unknown,
          ...failed.more,
        });
      },
    );
    return { work };
  };
  const wait = async ({ work }: Fields) => {
    const line = lines.get(work as string)!;
    while (!line.news.length)
      await new Promise<void>((resolve) => {
        line.arrived = resolve;
      });
    return line.news.shift()!;
  };
  const request: Client["request"] = async (method, body) => {
    const { kind } = body as Fields;
    let data: Fields | null = null;
    let status = "ok";
    if (method === "release.delivery.begin") {
      data = begin(body as Fields);
      if (kind === "sweep" && script.loseSweep?.())
        throw new Error("the answer is lost");
    } else if (method === "release.delivery.wait")
      data = await wait(body as Fields);
    else if (method === "release.delivery.cancel") {
      data = {};
      if (kind !== "sweep") script.cancel();
      else if ((await script.endSweep?.()) === false) status = "refused";
    }
    if (!data) throw new Error(`not asked of the delivery: ${method}`);
    return {
      requestId: "request",
      context: { profileId: "profile", backendGeneration: "1" },
      status,
      data,
    } as unknown as Outcome;
  };
  return { core: { request }, works };
}
type Tell = (state: Fields) => void;

const refusal = ({ code, retryAt }: Refused) =>
  new Failed(
    failureCode(code),
    false,
    retryAt === undefined ? {} : { retryAt: String(retryAt) },
  );
const lost = ({ kind, certainty, reason }: Lost) =>
  new Failed(
    failureCode(kind),
    certainty === "unknown",
    reason === undefined ? {} : { reason },
  );

/** The durable write can succeed even when a test loses its answer. */
export async function scriptPreparation(
  file: string,
  body: Fields,
  handle: string,
  source: string,
  place = (from: string, to: string) => fs.rename(from, to),
) {
  const bytes = await fs.readFile(file);
  const ready = JSON.parse(bytes.toString("utf8"));
  if (
    handle !== ready.handle ||
    createHash("sha256").update(bytes).digest("hex") !== body.record ||
    ready.operation !== null ||
    ready.preparation
  )
    throw uncertain();
  const { operationId, version, digest, buildId } = body;
  ready.preparation = {
    operationId,
    source: { digest, version, buildId },
    target: manifestTarget(ready.manifest),
  };
  const directory = path.join(path.dirname(file), String(operationId));
  await fs.mkdir(directory, { mode: 0o700 });
  await fs.writeFile(
    path.join(directory, "slot-binding.json"),
    installedSlotBindingBytes(
      ready.preparation,
      body.slot === "/Applications/Farol.app" ? "shared" : "legacy",
    ),
    { mode: 0o600, flag: "wx" },
  );
  // Give this verification a disposable bundle. As in Go, publish its
  // identity before the move and never rewrite the record on a late return.
  const extracted = source + ".verified-" + operationId;
  await fs.cp(source, extracted, {
    recursive: true,
    force: false,
    errorOnExist: true,
  });
  const destination = path.join(
    path.dirname(file),
    String(operationId),
    "staged.app",
  );
  ready.stagedIdentity = stageIdentityOf(
    await fs.lstat(extracted, { bigint: true }),
  );
  const written = JSON.stringify(ready) + "\n";
  await fs.writeFile(file, written);
  await place(extracted, destination);
  return { record: createHash("sha256").update(written).digest("hex") };
}

async function scriptDispatchIntent(file: string, body: Fields) {
  const bytes = await fs.readFile(file);
  const ready = JSON.parse(bytes.toString("utf8"));
  if (
    createHash("sha256").update(bytes).digest("hex") !== body.record ||
    !ready.stagedIdentity ||
    ready.preparation?.operationId !== body.operationId ||
    ready.operation !== null
  )
    throw uncertain();
  ready.operation = ready.preparation;
  delete ready.preparation;
  const written = JSON.stringify(ready) + "\n";
  await fs.writeFile(file, written);
  return { record: createHash("sha256").update(written).digest("hex") };
}

/** Scripted record publication; it is not evidence of Go or native durability. */
async function scriptRecordSpawn(file: string, body: Fields) {
  const bytes = await fs.readFile(file);
  const ready = JSON.parse(bytes.toString("utf8"));
  const pid =
    typeof body.pid === "string" && /^[1-9][0-9]*$/u.test(body.pid)
      ? Number(body.pid)
      : NaN;
  if (
    createHash("sha256").update(bytes).digest("hex") !== body.record ||
    ready.operation?.operationId !== body.operationId ||
    !ready.stagedIdentity ||
    !Number.isSafeInteger(pid) ||
    pid <= 1 ||
    (body.processStart === undefined
      ? ready.helper != null
      : typeof body.processStart !== "string" ||
        !body.processStart ||
        ready.helper?.pid !== pid ||
        ready.helper?.processStart !== null)
  )
    throw uncertain();
  ready.helper = { pid, processStart: body.processStart ?? null };
  const written = JSON.stringify(ready) + "\n";
  if (
    createHash("sha256")
      .update(await fs.readFile(file))
      .digest("hex") !== body.record
  )
    throw uncertain();
  await fs.writeFile(file, written);
  return { record: createHash("sha256").update(written).digest("hex") };
}

/** The records of one launch, as Go writes them, around a scripted helper. Which
 * end of a helper proves that nothing was done is Go's rule and is tested there. */
export async function scriptLaunch(
  root: string,
  body: Fields,
  helper: DeliveryScript["helper"],
) {
  const file = path.join(root, "ready.json");
  const operationId = String(body.operationId);
  const deadlineAt = Number(body.deadlineMillis);
  const unknown = (code: string, reason?: string) => ({
    outcome: "unknown",
    code,
    ...(reason ? { reason } : {}),
  });
  const staged = path.join(root, operationId, "staged.app");
  const unchanged = async (identity: unknown) =>
    JSON.stringify(
      stageIdentityOf(await fs.lstat(staged, { bigint: true })),
    ) === JSON.stringify(identity);
  const read = async () => JSON.parse(await fs.readFile(file, "utf8"));
  const late = () => Date.now() >= deadlineAt;
  let record: string;
  try {
    if (!(await unchanged((await read()).stagedIdentity))) throw uncertain();
    ({ record } = await scriptDispatchIntent(file, body));
  } catch {
    return unknown("UPDATE_STAGING_OUTCOME_UNKNOWN");
  }
  const { operation, stagedIdentity } = await read();
  let handoff: HelperLaunch;
  try {
    if (!helper) throw new Error("no helper was scripted");
    if (late()) throw uncertain();
    handoff = await helper(
      applyRequest({
        installLocation:
          body.slot === "/Applications/Farol.app" ? "shared" : "legacy",
        operationId,
        stagedIdentity,
        source: operation.source,
        target: operation.target,
        quitApply: body.quit === true,
        ownPid: Number(body.pid),
        processStart: String(body.processStart),
        ...(body.presentation ? { presentation: "sidecar-only" as const } : {}),
      }),
      {
        image: { app: String(body.app), digest: String(body.digest) },
        deadlineAt,
        recordSpawn: async ({ pid }) => {
          const child = { operationId, pid: String(pid) };
          ({ record } = await scriptRecordSpawn(file, { ...child, record }));
          ({ record } = await scriptRecordSpawn(file, {
            ...child,
            record,
            processStart: await captureInstalledProcessStart(pid!),
          }));
        },
        beforeRequest: async () => {
          const bytes = await fs.readFile(file);
          if (
            createHash("sha256").update(bytes).digest("hex") !== record ||
            late()
          )
            throw uncertain();
        },
      },
    );
  } catch {
    return unknown(
      body.quit === true && late()
        ? "UPDATE_QUIT_OUTCOME_UNKNOWN"
        : "UPDATE_HANDOFF_UNKNOWN",
    );
  }
  if (handoff.status === "ready") return { outcome: "accepted" };
  if (handoff.status !== "refused" && handoff.status !== "not_started")
    return unknown("UPDATE_HANDOFF_UNKNOWN");
  const refused = handoff.status === "refused";
  const code = refused ? "UPDATE_HELPER_REFUSED" : "UPDATE_HELPER_NOT_STARTED";
  const { reason } = handoff;
  // A refusal whose process does not end in time proves nothing.
  const end = await Promise.race([
    handoff.operation.completion,
    new Promise<null>((resolve) => setTimeout(resolve, 3000, null)),
  ]);
  const proven = refused
    ? end?.code === 70 &&
      end.signal === null &&
      end.protocolError === null &&
      end.terminal?.phase === "refused" &&
      end.terminal.error === reason
    : handoff.operation.pid === null &&
      end !== null &&
      end.signal === null &&
      end.terminal === null &&
      end.protocolError === reason &&
      (reason === "helper_spawn_failed"
        ? end.code !== null && end.code < 0
        : end.code === null);
  if (!proven)
    return unknown(
      refused ? "UPDATE_HELPER_REFUSED" : "UPDATE_HANDOFF_UNKNOWN",
      reason,
    );
  const save = async (ready: Fields) => {
    const written = JSON.stringify(ready) + "\n";
    await fs.writeFile(file, written);
    return createHash("sha256").update(written).digest("hex");
  };
  try {
    const bytes = await fs.readFile(file);
    if (
      createHash("sha256").update(bytes).digest("hex") !== record ||
      !(await unchanged(stagedIdentity))
    )
      throw uncertain();
    await fs.writeFile(
      path.join(root, `${operationId}-refusal.json`),
      `${JSON.stringify({
        schema: "farol.update-refusal/1",
        action: "apply",
        operation,
        code: reason,
      })}\n`,
      { mode: 0o600 },
    );
    // A preparation again until its copy is gone, then only an offer.
    const kept = JSON.parse(bytes.toString("utf8"));
    const offered = { ...kept, operation: null, helper: null };
    await save({ ...offered, preparation: operation });
    await fs.rm(staged, { recursive: true, force: true });
    delete offered.stagedIdentity;
    record = await save(offered);
  } catch {
    return unknown("UPDATE_STAGING_OUTCOME_UNKNOWN", reason);
  }
  return { outcome: "blocked", code, reason, record };
}
