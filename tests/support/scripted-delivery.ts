import { createHash, randomBytes } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import type { Client } from "../../apps/desktop/bridge/client";
import type { Outcome } from "../../apps/desktop/bridge/wire";
import { installedSlotBindingBytes } from "../../src/modules/release/infra/native/binding";
import { manifestTarget } from "../../apps/desktop/update/identity";
import { applyRequest } from "../../apps/desktop/update/request";
import {
  applyRefusalRecord,
  cleanupMarkerFor,
  downloadIntentFor,
  interruptedDownloadRecord,
  newDownloadStage,
  stageIdentityOf,
} from "../../apps/desktop/update/intent";
import {
  downloadFailureCode,
  downloadIntentConflicts,
} from "../../apps/desktop/update/stage";
import {
  captureInstalledProcessStart,
  type InstalledUpdateLaunch,
} from "../../src/modules/release/infra/native/helper";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";
import { packageMatchesRelease } from "../../src/modules/release/app/github-release";
import type {
  PackageIdentity,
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
  ): Promise<InstalledUpdateLaunch>;
  /** What the records say of a restart, once nothing is unpacked any more. */
  recover?: InstalledUpdaterPorts["recover"];
}>;

export type ScriptedRequest = ReturnType<typeof applyRequest>;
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
  // The rules of a settlement are Go's and are tested there. Here they are those of
  // the route that has no engine, behind the cleanup that only an engine does.
  let cleaned: Fields | undefined;
  const cleanup = async () => {
    const said = await script.cleanup?.();
    return (
      said ?? { complete: await present(root), incomplete: false, kept: 0 }
    );
  };
  const reconcile = async () => {
    const stays = await script.reconcile?.();
    if (stays) throw uncertain(stays);
    const intent = JSON.parse(await fs.readFile(pending, "utf8")) as Parameters<
      typeof interruptedDownloadRecord
    >[0];
    await fs.rm(file(`download-${intent.download!.id}`), {
      recursive: true,
      force: true,
    });
    await write(
      file("last-interrupted-download.json"),
      interruptedDownloadRecord(intent, new Date().toISOString()),
    );
    await fs.unlink(pending);
  };
  const settle = async (body: Fields) => {
    if (!script.recover) throw new Error("nobody said what the records say");
    const recover = () =>
      script.recover!().catch(() => {
        throw uncertain("UPDATE_RECOVERY_UNAVAILABLE");
      });
    const record = async (name: string) =>
      JSON.parse(await fs.readFile(file(name), "utf8").catch(() => "null"));
    cleaned ??= await cleanup();
    const kept = await record("ready.json");
    if (kept?.preparation && !body.source) return { outcome: "source" };
    // Model only the engine's witnessed preparation cleanup. Never infer ownership
    // from a directory name or ask the engine-less route to remove the bundle.
    if (kept?.operation === null && kept.preparation) {
      const op = kept.preparation;
      if (
        typeof op.operationId !== "string" ||
        !/^[a-f0-9]{32}$/u.test(op.operationId)
      )
        throw uncertain("UPDATE_PREPARATION_UNRECONCILED");
      const directory = file(op.operationId);
      const staged = path.join(directory, "staged.app");
      if (await present(staged)) {
        const source = body.source as Fields | undefined;
        const expected = op.source;
        const tmp = await fs.realpath(os.tmpdir());
        const realRoot = await fs.realpath(root);
        const relative = path.relative(tmp, realRoot);
        if (!relative || relative.startsWith("..") || path.isAbsolute(relative))
          throw uncertain("UPDATE_PREPARATION_UNRECONCILED");
        const parentStat = await fs.lstat(directory);
        const stageStat = await fs.lstat(staged, { bigint: true });
        const binding = path.join(directory, "slot-binding.json");
        const bindingStat = await fs.lstat(binding);
        const names = await fs.readdir(directory);
        const image =
          body.slot === "/Applications/Farol.app" ? "shared" : "legacy";
        const target = manifestTarget(kept.manifest);
        if (
          !parentStat.isDirectory() ||
          !stageStat.isDirectory() ||
          !bindingStat.isFile() ||
          names.length !== 2 ||
          !names.includes("staged.app") ||
          !names.includes("slot-binding.json") ||
          (await present(file("restore-pending.json"))) ||
          !kept.stagedIdentity ||
          JSON.stringify(stageIdentityOf(stageStat)) !==
            JSON.stringify(kept.stagedIdentity) ||
          !source?.digest ||
          expected?.digest !== source.digest ||
          expected?.version !== body.version ||
          expected?.buildId !== body.buildId ||
          op.target?.digest !== target.digest ||
          op.target?.version !== target.version ||
          op.target?.buildId !== target.buildId ||
          !(await fs.readFile(binding)).equals(
            installedSlotBindingBytes(op, image),
          )
        )
          throw uncertain("UPDATE_PREPARATION_UNRECONCILED");
        // A changed record is no authority to remove the previously inspected copy.
        if (JSON.stringify(await record("ready.json")) !== JSON.stringify(kept))
          throw uncertain("UPDATE_PREPARATION_UNRECONCILED");
        await fs.rm(staged, { recursive: true, force: false });
      }
    }
    const marker = file("package-cleanup-pending.json");
    if (await present(marker)) {
      // An unfinished copy goes behind the marker too.
      await recover();
      const { handle, operationRoot } = await record(
        "package-cleanup-pending.json",
      );
      if (
        cleaned.complete !== true ||
        !handle.startsWith(`${root}/`) ||
        (operationRoot &&
          (await present(path.join(operationRoot, "staged.app"))))
      )
        throw uncertain();
      await fs.unlink(marker);
    }
    const interrupted = !kept && (await present(pending));
    if (interrupted) await reconcile();
    if (kept?.operation === null) {
      if (!body.source) return { outcome: "source" };
      if (!(body.source as Fields).digest && !kept.preparation)
        throw uncertain("UPDATE_SOURCE_IDENTITY_UNCONFIRMED");
      if (cleaned.complete !== true)
        throw uncertain("UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED");
    }
    // A verified, committed pair is settled by the engine. The standalone
    // supervisor deliberately refuses to retire another producer's record.
    if (kept && (await present(pending))) {
      const intent = await record("download-pending.json");
      if (
        !intent?.download ||
        !kept.manifest ||
        kept.preparation ||
        downloadIntentConflicts(intent, kept, kept.manifest)
      )
        throw uncertain("UPDATE_STAGING_OUTCOME_UNKNOWN");
      const prior = await digestOf(pending);
      const ready = await digestOf(file("ready.json"));
      const judged = await script.verify(kept.handle, kept.manifest);
      if (!judged.ok) throw lost(judged);
      if (!packageMatchesRelease(judged.value.identity, kept.manifest))
        throw uncertain("UPDATE_PACKAGE_MISMATCH");
      await script.discard(kept.handle);
      if (
        prior !== (await digestOf(pending)) ||
        ready !== (await digestOf(file("ready.json")))
      )
        throw uncertain("UPDATE_STAGING_OUTCOME_UNKNOWN");
      await fs.unlink(pending);
      return {
        outcome: "ready",
        handle: kept.handle,
        downloadId: kept.downloadId,
        record: ready,
        manifest: kept.manifest,
        ...(kept.notes ? { notes: kept.notes } : {}),
      };
    }
    const said = await recover();
    if (!said.ok && said.recoveryRequired !== false) throw uncertain(said.code);
    if (said.ok && said.update) {
      const { handle, manifest, notes } = said.update;
      const { downloadId } = await record("ready.json");
      return {
        outcome: "ready",
        handle,
        ...(downloadId ? { downloadId } : {}),
        record: await digestOf(file("ready.json")),
        manifest,
        ...(notes ? { notes } : {}),
      };
    }
    const receipt = await record("last-update.json");
    const declined =
      receipt?.phase === "rolled_back"
        ? { declinedBuildId: receipt.operation.target.buildId }
        : {};
    if (!said.ok)
      return { outcome: "settled", phase: "rolled_back", ...declined };
    return {
      outcome: interrupted && !receipt ? "interrupted" : "idle",
      ...declined,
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
      const stage = newDownloadStage(downloadId, {
        pid: process.pid,
        processStart: "fixture-start",
      });
      const intent = downloadIntentFor(manifest, stage);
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
    downloadFailureCode(code),
    false,
    retryAt === undefined ? {} : { retryAt: String(retryAt) },
  );
const lost = ({ kind, certainty, reason }: Lost) =>
  new Failed(
    downloadFailureCode(kind),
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
  let handoff: InstalledUpdateLaunch;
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
      `${JSON.stringify(applyRefusalRecord(operation, reason))}\n`,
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
