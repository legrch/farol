// Starts the engine as a child of this process and connects to it. The start is
// one-shot: a child that does not answer its handshake is ended here, never
// replaced.
import {
  spawn,
  type ChildProcessWithoutNullStreams,
  type StdioOptions,
} from "node:child_process";
import { isAbsolute } from "node:path";
import type { Writable } from "node:stream";
import { StartAbandoned, unlessAbandoned } from "./abandon.ts";
import { Client } from "../client.ts";
import { BridgeError } from "../errors.ts";
import {
  copyNativeCodexReadLaunch,
  copyShellMetadata,
  nativeArguments,
  refuseInvalidNative,
  refuseInvalidStartup,
  startupArguments,
  writeShellMetadata,
  type NativeCoreLaunch,
} from "./launch.ts";
import { protocolMajor, protocolMinor, validate } from "../wire.ts";

/**
 * The engine asks GitHub itself, and trusts only the authorities of this Mac. It
 * refuses to ask at all where these name others, as a shell that started the app
 * may do for its own tools.
 */
export function engineEnvironment(
  environment: NodeJS.ProcessEnv,
): NodeJS.ProcessEnv {
  const kept = { ...environment };
  delete kept["SSL_CERT_FILE"];
  delete kept["SSL_CERT_DIR"];
  delete kept.FAROL_DESKTOP_BUILD_ENVIRONMENT;
  return kept;
}

export async function spawnCore(
  executable: string,
  profileId: string,
  buildId: string,
  timeoutMs = 2000,
  native?: NativeCoreLaunch,
  checkSettings?: string,
): Promise<Client> {
  const codexRead = native ? copyNativeCodexReadLaunch(native) : undefined;
  refuseInvalidStartup(native);
  if (native?.abandon?.aborted) throw new StartAbandoned(true);
  if (!isAbsolute(executable))
    throw new BridgeError("refused", "executable_path_required");
  if (
    !validate("Handshake", {
      protocolMajor,
      protocolMinor,
      buildId,
      profileId,
    })
  )
    throw new BridgeError("refused", "invalid_handshake");
  if (!Number.isFinite(timeoutMs) || timeoutMs <= 0 || timeoutMs > 30000)
    throw new BridgeError("refused", "invalid_deadline");
  const args = ["serve"];
  if (native) {
    refuseInvalidNative(native);
    args.push(...nativeArguments(native));
  } else args.push("--profile", profileId);
  if (checkSettings !== undefined) {
    if (native) throw new BridgeError("refused", "invalid_native_launch");
    args.push("--check-settings", checkSettings);
  }
  args.push(...startupArguments(native, codexRead));
  const shellMetadata = copyShellMetadata(native);
  if (shellMetadata) args.push("--shell-support-fd", "3");
  native?.beforeSpawn?.();
  // stdin/stdout/stderr remain pipes in both variants. The fourth stream is
  // private startup input only, never part of the ordinary RPC protocol.
  const child = spawn(executable, args, {
    env: engineEnvironment(process.env),
    stdio: childStreams(shellMetadata),
  }) as ChildProcessWithoutNullStreams;
  const client = new Client(
    child,
    true,
    native?.onLifecycleObservation,
    native?.hostLifetimeId !== undefined && native.childLaunchId !== undefined
      ? {
          hostLifetimeId: native.hostLifetimeId,
          childLaunchId: native.childLaunchId,
        }
      : undefined,
    native?.onStartReading,
  );
  let metadataPipe: Writable | undefined;
  try {
    const startupDeadline = performance.now() + timeoutMs;
    if (shellMetadata) {
      const stream = child.stdio[3];
      if (!stream || !("end" in stream) || typeof stream.end !== "function")
        throw new BridgeError("unavailable", "shell_metadata_pipe_unavailable");
      metadataPipe = stream as Writable;
      await unlessAbandoned(
        writeShellMetadata(metadataPipe, shellMetadata, timeoutMs),
        native?.abandon,
      );
    }
    const handshakeBudget = shellMetadata
      ? startupDeadline - performance.now()
      : timeoutMs;
    if (handshakeBudget <= 0)
      throw new BridgeError("unavailable", "shell_metadata_startup_timeout");
    await unlessAbandoned(
      client.handshake(
        { protocolMajor, protocolMinor, buildId, profileId },
        handshakeBudget,
        timeoutMs,
      ),
      native?.abandon,
    );
    return client;
  } catch (error) {
    metadataPipe?.destroy();
    if (native?.abandon?.aborted) {
      // A cleanup that is not confirmed is thrown as such, and an engine that
      // had failed and did not end cleanly keeps the reason of its failure.
      const clean = await client.abandon();
      if (clean || error instanceof StartAbandoned)
        throw new StartAbandoned(clean);
      throw error;
    }
    await client.close();
    throw error;
  }
}

function childStreams(shellMetadata: Buffer | undefined): StdioOptions {
  return [
    "pipe",
    "pipe",
    "pipe",
    ...(shellMetadata ? (["pipe"] as const) : []),
  ];
}
