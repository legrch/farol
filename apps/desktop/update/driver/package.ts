// The update package on its way: found again, searched for, downloaded or
// imported, and kept. The engine names a package by its facts, and the ports are
// given the very one they gave.
import { randomUUID } from "node:crypto";
import type {
  InstalledUpdaterPorts,
  ReadyUpdate,
  UpdateDownloadProgress,
} from "../../../../src/modules/release/contract/updater";
import type {
  Json,
  ReleaseUpdateEffect,
  ReleaseUpdatePackage,
} from "../../bridge/wire.ts";
import { DONE, failure, LOST } from "./answer.ts";
import type { Channel } from "./channel.ts";
import type { Lifetime, Refusal } from "./lifetime.ts";
import { text } from "./view.ts";

const MAX_PACKAGE_BYTES = 2_147_483_648;

function admissible(
  value: Extract<UpdateDownloadProgress, { stage: "transferring" }>,
  last: number,
  total: number | undefined,
): boolean {
  return (
    Number.isSafeInteger(value.receivedBytes) &&
    Number.isSafeInteger(value.totalBytes) &&
    value.receivedBytes >= 0 &&
    value.receivedBytes >= last &&
    value.receivedBytes <= value.totalBytes &&
    value.totalBytes > 0 &&
    value.totalBytes <= MAX_PACKAGE_BYTES &&
    (total === undefined || value.totalBytes === total)
  );
}

export class Packages {
  private readonly packages = new Map<string, ReadyUpdate>();

  constructor(
    private readonly life: Lifetime,
    private readonly channel: Channel,
  ) {}

  async recover(): Promise<Json> {
    const found = await this.life.ports.recover();
    if (!found.ok) return failure(found);
    return {
      result: "restored",
      restored: {
        ...(found.update ? { package: this.keep(found.update) } : {}),
        ...text("blockedBy", found.blockedBy),
      },
    };
  }

  async discover(): Promise<Json> {
    const { limit } = this.life;
    const found =
      limit && this.life.ports.now() < limit.retryAt
        ? limit
        : await this.life.ports.discover();
    if (!found.ok) return this.limited(found);
    const { release, choices } = found;
    return {
      result: "found",
      found: {
        available: release !== null,
        ...text("version", release?.version),
        ...text("buildId", release?.buildId),
        ...text("notes", release?.notes),
        ...text("declinedBuildId", found.declinedBuildId),
        choices: {
          read: choices !== null,
          ...text("skippedVersion", choices?.skippedVersion),
          ...text("deferredVersion", choices?.deferredVersion),
        },
      },
    };
  }

  async download(id: string, effect: ReleaseUpdateEffect): Promise<Json> {
    return this.transfer(id, effect.buildId!);
  }

  async prepareLocal(): Promise<Json> {
    return this.staged(await this.life.ports.prepareLocal!());
  }

  async retain(effect: ReleaseUpdateEffect): Promise<Json> {
    const refusal = await this.life.ports.retain(this.named(effect));
    return refusal ? failure(refusal) : DONE;
  }

  private keep(update: ReadyUpdate): Json {
    const manifest = update.manifest;
    const value: ReleaseUpdatePackage = {
      handle: update.handle,
      version: manifest.version,
      buildId: manifest.buildId,
      archiveSha256: manifest.archiveSha256,
      artifactSha256: manifest.artifactSha256,
      ...text("notes", update.notes),
    };
    this.packages.set(`${value.handle} ${value.buildId}`, update);
    return value as unknown as Json;
  }

  // Go names a package by its facts; the port takes the one it gave.
  named(effect: ReleaseUpdateEffect): ReadyUpdate {
    const named = effect.package;
    const update =
      named && this.packages.get(`${named.handle} ${named.buildId}`);
    if (
      !update ||
      named.handle !== update.handle ||
      named.version !== update.manifest.version ||
      named.buildId !== update.manifest.buildId ||
      named.archiveSha256 !== update.manifest.archiveSha256 ||
      named.artifactSha256 !== update.manifest.artifactSha256
    )
      throw new Error("update package unknown");
    return update;
  }

  private staged(
    result: Awaited<ReturnType<InstalledUpdaterPorts["download"]>>,
  ): Json {
    return result.ok
      ? { result: "staged", package: this.keep(result.update) }
      : this.limited(result);
  }

  // A refused search or download, with the end of the limit it met.
  private limited(
    result: Omit<Refusal, "retryAt"> & { retryAt?: number },
  ): Json {
    const refused = failure(result);
    const { ok, code, retryAt } = result;
    if (
      refused === LOST ||
      retryAt === undefined ||
      !Number.isSafeInteger(retryAt) ||
      retryAt < 0
    )
      return refused;
    this.life.limit = { ok, code, retryAt };
    return { ...(refused as object), retryAt: String(retryAt) };
  }

  // At most one progress request is out and the newest value waits for it; the
  // last one is sent before the download is answered.
  private async transfer(effect: string, buildId: string): Promise<Json> {
    let open = true;
    let last = -1;
    let total: number | undefined;
    let verifying = false;
    let next: Json | null = null;
    let sending: Promise<void> | null = null;
    const send = async () => {
      while (next !== null && !this.life.lost) {
        const body = next;
        next = null;
        const reply = await this.channel.call(
          "release.update.progress",
          body,
          randomUUID(),
        );
        if (reply.kind === "refused") break;
      }
      sending = null;
    };
    const report = (value: UpdateDownloadProgress): void => {
      if (!open || verifying || this.life.lost) return;
      if (value.stage === "verifying") {
        verifying = true;
        next = { effect, stage: "verifying" };
      } else if (
        value.stage === "transferring" &&
        admissible(value, last, total)
      ) {
        last = value.receivedBytes;
        total = value.totalBytes;
        next = {
          effect,
          stage: "transferring",
          receivedBytes: String(last),
          totalBytes: String(total),
        };
      } else return;
      sending ??= send();
    };
    try {
      return this.staged(await this.life.ports.download(buildId, report));
    } finally {
      open = false;
      await sending;
    }
  }
}
