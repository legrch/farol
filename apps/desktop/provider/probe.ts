import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { constants as fsConstants } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";

import {
  inspectCodexHostContract,
  inspectCodexHandoffHostContract,
  inspectCodexFollowupHostContract,
  CODEX_VERSION_OUTPUT,
  inspectCodexMessageHostContract,
  inspectCodexInterruptHostContract,
  type CodexHostContract,
  type CodexHandoffHostContract,
  type CodexFollowupSchemaWitness,
  type CodexMessageSchemaWitness,
  type CodexInterruptSchemaWitness,
} from "./contract";

const NO_FOLLOW = fsConstants.O_NOFOLLOW ?? 0;
const CLOSE_ON_EXEC =
  (fsConstants as typeof fsConstants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0;
// Real Codex binaries run 210-224 MiB on disk; Legacy's own dependency scan
// already treats 512 MiB as the ceiling for a trusted executable, so this
// probe matches it instead of refusing a genuine Codex install.
const MAX_EXECUTABLE_BYTES = 512 * 1_024 * 1_024;
const VERSION_TIMEOUT_MS = 5_000;
const SCHEMA_TIMEOUT_MS = 15_000;
const MAX_OUTPUT_BYTES = 256 * 1_024;
// How long a probe that was asked to end has before it is killed.
const END_GRACE_MS = 1_000;
const SAFE_PATH = [
  "/opt/homebrew/bin",
  "/usr/local/bin",
  "/usr/bin",
  "/bin",
  "/usr/sbin",
  "/sbin",
].join(":");

export type CodexProbeCommand = Readonly<{
  executablePath: string;
  arguments: readonly string[];
  cwd: string;
  environment: Readonly<Record<string, string>>;
  timeoutMs: number;
  maxBufferBytes: number;
  signal?: AbortSignal | undefined;
}>;

export type CodexProbeRunner = (
  command: CodexProbeCommand,
) => Promise<Readonly<{ stdout: string; stderr: string }>>;

type TaskSourceBinding = Readonly<{
  executablePath: string;
  executableSha256: string;
  baseSchemaSha256: string;
}>;

type TaskSourceFailure =
  | "CODEX_HOST_SCHEMA_UNSAFE"
  | "CODEX_HOST_SCHEMA_INVALID"
  | "CODEX_HOST_HANDOFF_UNAVAILABLE"
  | "CODEX_HOST_FOLLOWUP_UNAVAILABLE"
  | "CODEX_HOST_TASK_SOURCE_CHANGED"
  | "CODEX_HOST_TASK_SOURCE_UNCONFIRMED";

// What the two further control inspectors may refuse with. It is held in memory
// only, so the saved handoff and follow-up codes stay what they are.
type TaskControlRefusal =
  | TaskSourceFailure
  | "CODEX_HOST_MESSAGE_UNAVAILABLE"
  | "CODEX_HOST_INTERRUPT_UNAVAILABLE";

/** Generated source evidence only; neither a serving grant nor Task admission. */
export type CodexTaskSourceWitness<T> = TaskSourceBinding &
  (
    | Readonly<{ status: "supported"; contract: T }>
    | Readonly<{ status: "unavailable"; code: TaskSourceFailure }>
  );

export type CodexHostProbe = CodexHostContract &
  Readonly<{
    executablePath: string;
    executableSha256: string;
    taskSource: Readonly<{
      handoff: CodexTaskSourceWitness<CodexHandoffHostContract>;
      followup: CodexTaskSourceWitness<CodexFollowupSchemaWitness>;
    }>;
    // What was proven of the further controls of a handed off task: without the
    // message one it gets no create and no follow-up, without the interrupt one
    // no stop. Go holds them for its publications; no saved form has a place.
    // messageLacking says that Codex was read and has no message proof, which
    // gives a lost message up for good: a read that failed says nothing.
    taskControls: Readonly<{
      messageLacking?: true;
      message?: CodexMessageSchemaWitness;
      interrupt?: CodexInterruptSchemaWitness;
    }>;
    // Why one is missing although the saved project handoff is supported.
    taskControlsRefused: Readonly<{
      message: TaskControlRefusal | null;
      interrupt: TaskControlRefusal | null;
    }>;
  }>;

type ProbeDependencies = Readonly<{ run?: CodexProbeRunner }>;

function probeError(code: string): never {
  throw new Error(code);
}

// The one message every caller reads, with the baseline check that refused and
// the version it refused: the support row and the owner's sentence need both.
function incompatible(error: unknown, versionOutput: string): never {
  const code = error instanceof Error ? error.message : "";
  throw Object.assign(new Error("CODEX_HOST_INCOMPATIBLE"), {
    refused: {
      code: /^CODEX_HOST_[A-Z_]+$/u.test(code)
        ? code
        : "CODEX_HOST_INCOMPATIBLE",
      version: CODEX_VERSION_OUTPUT.exec(versionOutput)?.[1] ?? null,
    },
  });
}

function permittedOwner(uid: number): boolean {
  const effectiveUser = process.geteuid?.();
  return effectiveUser === undefined || uid === effectiveUser || uid === 0;
}

async function pinSelectedExecutable(executablePath: string): Promise<{
  canonicalPath: string;
  sha256: string;
}> {
  if (!path.isAbsolute(executablePath) || executablePath.includes("\0")) {
    probeError("CODEX_HOST_SELECTION_INVALID");
  }
  let selectedInfo;
  let canonicalPath;
  try {
    selectedInfo = await fs.lstat(executablePath);
    canonicalPath = await fs.realpath(executablePath);
  } catch {
    probeError("CODEX_HOST_EXECUTABLE_UNSAFE");
  }
  if (
    (!selectedInfo.isFile() && !selectedInfo.isSymbolicLink()) ||
    !permittedOwner(selectedInfo.uid)
  ) {
    probeError("CODEX_HOST_EXECUTABLE_UNSAFE");
  }

  let handle;
  try {
    handle = await fs.open(
      canonicalPath,
      fsConstants.O_RDONLY | NO_FOLLOW | CLOSE_ON_EXEC,
    );
  } catch {
    probeError("CODEX_HOST_EXECUTABLE_UNSAFE");
  }
  try {
    const info = await handle.stat();
    if (
      !info.isFile() ||
      info.size < 1 ||
      info.size > MAX_EXECUTABLE_BYTES ||
      !permittedOwner(info.uid) ||
      (info.mode & 0o111) === 0 ||
      (info.mode & 0o022) !== 0
    ) {
      probeError("CODEX_HOST_EXECUTABLE_UNSAFE");
    }
    const digest = createHash("sha256");
    // 1 MiB chunks: real Codex binaries are 200+ MiB and are hashed twice.
    const buffer = Buffer.allocUnsafe(1_024 * 1_024);
    let position = 0;
    for (;;) {
      const { bytesRead } = await handle.read(
        buffer,
        0,
        buffer.length,
        position,
      );
      if (bytesRead === 0) break;
      digest.update(buffer.subarray(0, bytesRead));
      position += bytesRead;
    }
    return { canonicalPath, sha256: digest.digest("hex") };
  } finally {
    await handle.close();
  }
}

// A probe removes its folder when it ends. The one a killed app left holds a
// generated schema nobody reads; it goes once no probe could still be running.
const ABANDONED_MS = 24 * 60 * 60 * 1000;

async function removeAbandonedProbes(root: string): Promise<void> {
  const before = Date.now() - ABANDONED_MS;
  for (const name of await fs.readdir(root).catch(() => [])) {
    if (!name.startsWith("probe-")) continue;
    const work = path.join(root, name);
    const info = await fs.lstat(work).catch(() => undefined);
    if (info?.isDirectory() && info.mtimeMs < before)
      await fs
        .rm(work, { recursive: true, force: true })
        .catch(() => undefined);
  }
}

async function prepareScratchRoot(root: string): Promise<void> {
  if (!path.isAbsolute(root) || root.includes("\0")) {
    probeError("CODEX_HOST_PROBE_FAILED");
  }
  try {
    await fs.mkdir(root, { recursive: true, mode: 0o700 });
    const info = await fs.lstat(root);
    if (
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      !permittedOwner(info.uid)
    ) {
      probeError("CODEX_HOST_PROBE_FAILED");
    }
    if ((info.mode & 0o077) !== 0) await fs.chmod(root, 0o700);
  } catch (error) {
    if (error instanceof Error && error.message === "CODEX_HOST_PROBE_FAILED") {
      throw error;
    }
    probeError("CODEX_HOST_PROBE_FAILED");
  }
}

// A probe past its time or past its output, or one that is given up, is ended
// with everything it started: the npm entry of Codex is a wrapper around the
// native program, and ending the wrapper alone leaves that program running. The
// probe runs in a group of its own, which is asked to end and then, what has
// not, is killed.
const runCodexProbe: CodexProbeRunner = async (command) =>
  new Promise((resolve, reject) => {
    // Nothing is started for a check that was already given up.
    if (command.signal?.aborted) {
      reject(new Error("CODEX_HOST_PROBE_FAILED"));
      return;
    }
    const child = spawn(command.executablePath, [...command.arguments], {
      cwd: command.cwd,
      env: { ...command.environment },
      detached: true,
      windowsHide: true,
    });
    const output: Buffer[] = [];
    const errors: Buffer[] = [];
    let ending = false;
    const signal = (name: NodeJS.Signals) => {
      if (child.pid === undefined) return;
      try {
        process.kill(-child.pid, name);
      } catch {
        // Nothing of the group is left.
      }
    };
    const end = () => {
      if (ending) return;
      ending = true;
      clearTimeout(limit);
      signal("SIGTERM");
      setTimeout(() => {
        signal("SIGKILL");
        // What left the group may still hold the pipes.
        child.stdout.destroy();
        child.stderr.destroy();
        reject(new Error("CODEX_HOST_PROBE_FAILED"));
      }, END_GRACE_MS);
    };
    const limit = setTimeout(end, command.timeoutMs);
    command.signal?.addEventListener("abort", end, { once: true });
    const settled = () => {
      clearTimeout(limit);
      command.signal?.removeEventListener("abort", end);
    };
    const collect = (into: Buffer[]) => {
      let bytes = 0;
      return (chunk: Buffer) => {
        bytes += chunk.length;
        if (bytes > command.maxBufferBytes) end();
        else into.push(chunk);
      };
    };
    child.stdout.on("data", collect(output));
    child.stderr.on("data", collect(errors));
    child.once("error", (error) => {
      settled();
      reject(error);
    });
    child.once("close", (code) => {
      if (ending) return;
      settled();
      if (code !== 0) reject(new Error("CODEX_HOST_PROBE_FAILED"));
      else
        resolve({
          stdout: Buffer.concat(output).toString("utf8"),
          stderr: Buffer.concat(errors).toString("utf8"),
        });
    });
  });

async function inspectTaskSource<T>(
  binding: TaskSourceBinding,
  inspect: () => Promise<T>,
): Promise<CodexTaskSourceWitness<T>> {
  try {
    return { ...binding, status: "supported", contract: await inspect() };
  } catch (error) {
    // Do not expose paths or parser diagnostics, and never substitute the base
    // digest for additional evidence. Missing files are schema-unsafe too.
    const code = error instanceof Error ? error.message : "";
    switch (code) {
      case "CODEX_HOST_SCHEMA_UNSAFE":
      case "CODEX_HOST_SCHEMA_INVALID":
      case "CODEX_HOST_HANDOFF_UNAVAILABLE":
      case "CODEX_HOST_FOLLOWUP_UNAVAILABLE":
      case "CODEX_HOST_TASK_SOURCE_CHANGED":
        return { ...binding, status: "unavailable", code };
      default:
        return {
          ...binding,
          status: "unavailable",
          code: "CODEX_HOST_TASK_SOURCE_UNCONFIRMED",
        };
    }
  }
}

type Control<W> = Readonly<{
  witness: W | null;
  refused: TaskControlRefusal | null;
}>;

async function inspectControl<W>(
  inspect: () => Promise<W>,
): Promise<Control<W>> {
  try {
    return { witness: await inspect(), refused: null };
  } catch (error) {
    const code = error instanceof Error ? error.message : "";
    switch (code) {
      case "CODEX_HOST_SCHEMA_UNSAFE":
      case "CODEX_HOST_SCHEMA_INVALID":
      case "CODEX_HOST_HANDOFF_UNAVAILABLE":
      case "CODEX_HOST_MESSAGE_UNAVAILABLE":
      case "CODEX_HOST_INTERRUPT_UNAVAILABLE":
      case "CODEX_HOST_TASK_SOURCE_CHANGED":
        return { witness: null, refused: code };
      default:
        return {
          witness: null,
          refused: "CODEX_HOST_TASK_SOURCE_UNCONFIRMED",
        };
    }
  }
}

// A control witness stands only over the supported handoff it was read with.
// Without one there is nothing to add to what the handoff itself says.
function bound<W extends Readonly<{ baseSchemaSha256: string }>>(
  control: Control<W>,
  handoff: CodexTaskSourceWitness<CodexHandoffHostContract>,
): Control<W> {
  if (handoff.status !== "supported") return { witness: null, refused: null };
  if (
    control.witness !== null &&
    control.witness.baseSchemaSha256 !== handoff.contract.schemaSha256
  )
    return { witness: null, refused: "CODEX_HOST_TASK_SOURCE_CHANGED" };
  return control;
}

export async function probeCodexHost(
  input: Readonly<{
    executablePath: string;
    scratchRoot: string;
    expectedDiscovery?: Readonly<{
      canonicalPath: string;
      sha256: string;
    }>;
    /** Gives the check up: a running command is ended and it fails. */
    signal?: AbortSignal;
  }>,
  dependencies: ProbeDependencies = {},
): Promise<CodexHostProbe> {
  const pinned = await pinSelectedExecutable(input.executablePath);
  if (
    input.expectedDiscovery !== undefined &&
    (input.expectedDiscovery.canonicalPath !== pinned.canonicalPath ||
      input.expectedDiscovery.sha256 !== pinned.sha256)
  ) {
    probeError("CODEX_HOST_DISCOVERY_CANDIDATE_STALE");
  }
  await prepareScratchRoot(input.scratchRoot);
  await removeAbandonedProbes(input.scratchRoot);
  const work = await fs.mkdtemp(path.join(input.scratchRoot, "probe-"));
  await fs.chmod(work, 0o700);
  const run = dependencies.run ?? runCodexProbe;
  const common = {
    executablePath: pinned.canonicalPath,
    cwd: work,
    environment: {
      PATH: `${path.dirname(pinned.canonicalPath)}:${SAFE_PATH}`,
      NO_COLOR: "1",
      TERM: "dumb",
    },
    maxBufferBytes: MAX_OUTPUT_BYTES,
    signal: input.signal,
  } as const;
  try {
    let versionOutput: string;
    try {
      versionOutput = (
        await run({
          ...common,
          arguments: ["--version"],
          timeoutMs: VERSION_TIMEOUT_MS,
        })
      ).stdout;
    } catch {
      probeError("CODEX_HOST_PROBE_FAILED");
    }
    const schemaRoot = path.join(work, "schema");
    try {
      await run({
        ...common,
        arguments: [
          "app-server",
          "generate-json-schema",
          "--experimental",
          "--out",
          schemaRoot,
        ],
        timeoutMs: SCHEMA_TIMEOUT_MS,
      });
    } catch {
      probeError("CODEX_HOST_PROBE_FAILED");
    }
    let contract: CodexHostContract;
    try {
      contract = await inspectCodexHostContract(schemaRoot, versionOutput);
    } catch (error) {
      incompatible(error, versionOutput);
    }
    const binding: TaskSourceBinding = {
      executablePath: pinned.canonicalPath,
      executableSha256: pinned.sha256,
      baseSchemaSha256: contract.schemaSha256,
    };
    let handoff = await inspectTaskSource(binding, () =>
      inspectCodexHandoffHostContract(schemaRoot, versionOutput),
    );
    let followup = await inspectTaskSource(binding, () =>
      inspectCodexFollowupHostContract(schemaRoot, versionOutput),
    );
    const message = await inspectControl(() =>
      inspectCodexMessageHostContract(schemaRoot, versionOutput),
    );
    const interrupt = await inspectControl(() =>
      inspectCodexInterruptHostContract(schemaRoot, versionOutput),
    );
    // All parsers consume this one generated directory before cleanup. Retain
    // the original base result even when additional evidence is unsupported.
    // A second source read/hash is not another executable/schema invocation.
    try {
      const afterBase = await inspectCodexHostContract(
        schemaRoot,
        versionOutput,
      );
      const afterExecutable = await pinSelectedExecutable(input.executablePath);
      if (
        afterBase.schemaSha256 !== contract.schemaSha256 ||
        afterExecutable.canonicalPath !== pinned.canonicalPath ||
        afterExecutable.sha256 !== pinned.sha256
      )
        probeError("CODEX_HOST_TASK_SOURCE_CHANGED");
      if (handoff.status === "supported") {
        const afterHandoff = await inspectCodexHandoffHostContract(
          schemaRoot,
          versionOutput,
        );
        if (
          afterHandoff.schemaSha256 !== handoff.contract.schemaSha256 ||
          handoff.contract.version !== contract.version ||
          handoff.contract.protocol !== contract.protocol
        )
          probeError("CODEX_HOST_TASK_SOURCE_CHANGED");
      }
      if (
        followup.status === "supported" &&
        (handoff.status !== "supported" ||
          followup.contract.baseSchemaSha256 !==
            handoff.contract.schemaSha256 ||
          followup.contract.protocol !== contract.protocol)
      )
        probeError("CODEX_HOST_TASK_SOURCE_CHANGED");
      // Files that moved only while the follow-up was read withdraw both too:
      // Go takes no host whose witnesses disagree on that.
      if (
        followup.status === "unavailable" &&
        followup.code === "CODEX_HOST_TASK_SOURCE_CHANGED"
      )
        probeError(followup.code);
    } catch {
      handoff = {
        ...binding,
        status: "unavailable",
        code: "CODEX_HOST_TASK_SOURCE_CHANGED",
      };
      followup = { ...handoff };
    }
    const proven = {
      message: bound(message, handoff),
      interrupt: bound(interrupt, handoff),
    };
    return {
      executablePath: pinned.canonicalPath,
      executableSha256: pinned.sha256,
      ...contract,
      taskSource: { handoff, followup },
      taskControls: {
        ...(proven.message.witness ? { message: proven.message.witness } : {}),
        ...(proven.message.refused === "CODEX_HOST_MESSAGE_UNAVAILABLE"
          ? { messageLacking: true }
          : {}),
        ...(proven.interrupt.witness
          ? { interrupt: proven.interrupt.witness }
          : {}),
      },
      taskControlsRefused: {
        message: proven.message.refused,
        interrupt: proven.interrupt.refused,
      },
    };
  } finally {
    await fs.rm(work, { recursive: true, force: true }).catch(() => undefined);
  }
}
