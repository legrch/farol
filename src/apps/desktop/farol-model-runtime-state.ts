import { randomBytes, randomUUID } from "node:crypto";
import { constants as fsConstants, type Stats } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";

// Private, on-disk state for the Farol Model loopback endpoint: the bearer
// token Codex authenticates with, the port the endpoint binds and reuses
// across launches, and a liveness marker the shipped token helper reads to
// tell "Farol is running" from "Farol is not running" without a network
// round trip. Every file here is 0600, inside a 0700 root this process owns
// — the same shape the Go core keeps the tunnel key in
// (`apps/engine/modules/computer/infra/repos/custody`).

const TOKEN_FILE = "model-endpoint-token";
const PORT_FILE = "model-endpoint-port";
const LIVENESS_FILE = "model-endpoint-liveness";

const NO_FOLLOW = fsConstants.O_NOFOLLOW ?? 0;
const CLOSE_ON_EXEC =
  (fsConstants as typeof fsConstants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0;

/**
 * The only shape a minted token ever has: 32 random bytes as base64url, 43
 * characters, nothing else. Anything on disk that does not match — an empty
 * file, a stray newline, a hand-edited value — is treated as no token at
 * all, so the endpoint can never end up accepting `Bearer ` with nothing
 * after it.
 */
const TOKEN_SHAPE = /^[A-Za-z0-9_-]{43}$/u;

export function isFarolModelToken(value: string): boolean {
  return TOKEN_SHAPE.test(value);
}

export type FarolModelLiveness = Readonly<{
  pid: number;
  port: number;
  startedAtIso: string;
}>;

function stateError(code: string): never {
  throw new Error(code);
}

const UUID =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u;
// The temporaries this process is writing now: they are no leftovers.
const writing = new Set<string>();
// Another Farol may write beside the same Codex config. No write takes this long.
const IN_USE_MILLISECONDS = 60_000;

/** A fresh name beside `target` for the bytes of one atomic write. */
export function claimTemporary(target: string): string {
  const temporary = path.join(
    path.dirname(target),
    `.${path.basename(target)}.${randomUUID()}.tmp`,
  );
  writing.add(temporary);
  return temporary;
}

/** Removes such a file, if the write did not already rename it away. */
export async function releaseTemporary(temporary: string): Promise<void> {
  await fs.rm(temporary, { force: true }).catch(() => undefined);
  writing.delete(temporary);
}

/** Takes every step, whatever became of the others, then throws the first failure. */
export async function takeEach(
  steps: readonly (() => Promise<void>)[],
): Promise<void> {
  const failures: unknown[] = [];
  for (const step of steps)
    await step().catch((error: unknown) => failures.push(error));
  if (failures.length > 0) throw failures[0];
}

/**
 * Removes the temporaries that writes of `target` left when their process died:
 * they hold the secret `target` was to hold. Only regular files of this user
 * under exactly the names above; a link is neither followed nor removed. A young
 * one may be the write of another process and is left to a later look. Throws
 * when one stays for either reason, so that nobody says the secret is gone.
 */
export async function sweepTemporaries(target: string): Promise<void> {
  const directory = path.dirname(target);
  const prefix = `.${path.basename(target)}.`;
  const names = await fs.readdir(directory).catch((error: unknown) => {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  });
  const left = names
    .filter(
      (name) =>
        name.startsWith(prefix) &&
        name.endsWith(".tmp") &&
        UUID.test(name.slice(prefix.length, -".tmp".length)),
    )
    .map((name) => path.join(directory, name))
    .filter((temporary) => !writing.has(temporary));
  await takeEach(left.map((temporary) => () => sweepTemporary(temporary)));
}

async function sweepTemporary(temporary: string): Promise<void> {
  const info = await fs.lstat(temporary).catch((error: unknown) => {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
    throw error;
  });
  if (!info?.isFile() || info.uid !== (process.geteuid?.() ?? info.uid)) return;
  const age = Date.now() - info.mtimeMs;
  if (age >= 0 && age < IN_USE_MILLISECONDS)
    throw new Error("A temporary file here may still be in use.");
  await fs.rm(temporary, { force: true });
}

async function atomicWrite(
  root: string,
  fileName: string,
  contents: string,
): Promise<void> {
  const target = path.join(root, fileName);
  await assertReplaceableTarget(target);
  const temporary = claimTemporary(target);
  let handle;
  try {
    handle = await fs.open(
      temporary,
      fsConstants.O_WRONLY |
        fsConstants.O_CREAT |
        fsConstants.O_EXCL |
        NO_FOLLOW |
        CLOSE_ON_EXEC,
      0o600,
    );
    await handle.writeFile(contents, "utf8");
    await handle.sync();
    await handle.close();
    handle = undefined;
    await fs.rename(temporary, target);
    await fs.chmod(target, 0o600);
  } finally {
    await handle?.close().catch(() => undefined);
    await releaseTemporary(temporary);
  }
}

function assertPrivateFile(info: Stats): void {
  const effectiveUser = process.geteuid?.();
  if (
    !info.isFile() ||
    info.isSymbolicLink() ||
    info.nlink !== 1 ||
    (effectiveUser !== undefined && info.uid !== effectiveUser) ||
    (info.mode & 0o077) !== 0
  ) {
    stateError("FAROL_MODEL_STATE_UNSAFE");
  }
}

async function assertReplaceableTarget(target: string): Promise<void> {
  try {
    assertPrivateFile(await fs.lstat(target));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return;
    throw error;
  }
}

async function readPrivateFile(
  root: string,
  fileName: string,
): Promise<string | undefined> {
  const target = path.join(root, fileName);
  try {
    assertPrivateFile(await fs.lstat(target));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
    throw error;
  }
  return fs.readFile(target, "utf8");
}

/**
 * Private on-disk state for one Farol Model endpoint instance: the bearer
 * token Codex authenticates with, the port persisted across launches, and a
 * liveness marker the token helper reads.
 */
export class FarolModelRuntimeState {
  constructor(private readonly root: string) {
    if (!path.isAbsolute(root) || root.includes("\0")) {
      throw new Error("FAROL_MODEL_STATE_ROOT_NOT_ABSOLUTE");
    }
  }

  async ensureRoot(): Promise<void> {
    await fs.mkdir(this.root, { recursive: true, mode: 0o700 });
    const info = await fs.lstat(this.root);
    const effectiveUser = process.geteuid?.();
    if (
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      (effectiveUser !== undefined && info.uid !== effectiveUser)
    ) {
      stateError("FAROL_MODEL_STATE_UNSAFE");
    }
    if ((info.mode & 0o077) !== 0) await fs.chmod(this.root, 0o700);
  }

  /**
   * Returns the current token, minting one on first use — and re-minting
   * when the file on disk is empty or does not hold a well-formed token. The
   * endpoint asks at its start, so a token a dead process left goes here too.
   */
  async ensureToken(): Promise<string> {
    await this.ensureRoot();
    await this.sweepToken();
    const existing = await this.currentToken();
    if (existing !== undefined) return existing;
    return this.rotateToken();
  }

  /** The current token, or undefined when there is none or the file is unusable. */
  async currentToken(): Promise<string | undefined> {
    await this.ensureRoot();
    const raw = await readPrivateFile(this.root, TOKEN_FILE);
    if (raw === undefined || !isFarolModelToken(raw)) return undefined;
    return raw;
  }

  /** Rotates the token on demand; the previous token stops authenticating. */
  async rotateToken(): Promise<string> {
    await this.ensureRoot();
    await this.sweepToken();
    const token = randomBytes(32).toString("base64url");
    await atomicWrite(this.root, TOKEN_FILE, token);
    return token;
  }

  // The endpoint reads the token file alone, so a copy that stays opens nothing
  // and stops no step here. The next one tries again.
  private async sweepToken(): Promise<void> {
    await sweepTemporaries(path.join(this.root, TOKEN_FILE)).catch(
      () => undefined,
    );
  }

  /**
   * Puts a token this process previously read back in place. Used only to
   * undo a rotation whose config-block rewrite then failed (S35-H2-1): the
   * owner's Codex config still carries the earlier literal, so leaving the
   * new token in place would silently stop that config authenticating.
   * Refuses anything that is not a well-formed token, so this can never
   * install a value a caller invented.
   */
  async restoreToken(token: string): Promise<void> {
    if (!isFarolModelToken(token)) {
      stateError("FAROL_MODEL_STATE_TOKEN_INVALID");
    }
    await this.ensureRoot();
    await atomicWrite(this.root, TOKEN_FILE, token);
  }

  /**
   * Removes the token file, so the endpoint answers every request 401
   * `FAROL_MODEL_TOKEN_UNSET` until a new one is minted (the next
   * `start()`, or the owner running Preview/Apply again).
   *
   * The one closed outcome left when a rotation cannot undo itself
   * (S35-H2-1R): the endpoint is holding a literal the owner's Codex
   * config does not carry, and the previous literal could not be put back.
   * Accepting nothing is safer than accepting a token the owner has no way
   * to produce and no way to see. Throws when the file exists and cannot
   * be removed; the caller must treat that as the failure it is.
   */
  async clearToken(): Promise<void> {
    await this.ensureRoot();
    await fs.rm(path.join(this.root, TOKEN_FILE), { force: true });
    await this.sweepToken();
  }

  async persistPort(port: number): Promise<void> {
    if (!Number.isInteger(port) || port <= 0 || port > 65535) {
      throw new Error("FAROL_MODEL_STATE_PORT_INVALID");
    }
    await this.ensureRoot();
    await atomicWrite(this.root, PORT_FILE, String(port));
  }

  async persistedPort(): Promise<number | undefined> {
    await this.ensureRoot();
    const raw = await readPrivateFile(this.root, PORT_FILE);
    if (raw === undefined) return undefined;
    const port = Number.parseInt(raw, 10);
    return Number.isInteger(port) && port > 0 && port <= 65535
      ? port
      : undefined;
  }

  async markLive(liveness: FarolModelLiveness): Promise<void> {
    await this.ensureRoot();
    await atomicWrite(this.root, LIVENESS_FILE, JSON.stringify(liveness));
  }

  async clearLiveness(): Promise<void> {
    await this.ensureRoot();
    await fs
      .rm(path.join(this.root, LIVENESS_FILE), { force: true })
      .catch(() => undefined);
  }

  /**
   * Reads the liveness marker and confirms the recorded process still
   * exists. A marker whose process is gone (a crash that skipped cleanup)
   * reads as not running, never as a stale positive.
   */
  async readLiveness(): Promise<FarolModelLiveness | undefined> {
    await this.ensureRoot();
    const raw = await readPrivateFile(this.root, LIVENESS_FILE);
    if (raw === undefined) return undefined;
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      return undefined;
    }
    if (
      typeof parsed !== "object" ||
      parsed === null ||
      typeof (parsed as { pid?: unknown }).pid !== "number" ||
      typeof (parsed as { port?: unknown }).port !== "number" ||
      typeof (parsed as { startedAtIso?: unknown }).startedAtIso !== "string"
    ) {
      return undefined;
    }
    const liveness = parsed as FarolModelLiveness;
    if (!processIsAlive(liveness.pid)) return undefined;
    return liveness;
  }
}

function processIsAlive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === "EPERM";
  }
}
