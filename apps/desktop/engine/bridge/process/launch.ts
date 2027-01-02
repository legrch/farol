import { homedir } from "node:os";
import { isAbsolute } from "node:path";
import type { Writable } from "node:stream";
import { BridgeError } from "../errors.ts";
import { safeIdentity, type BackendLifecycleObservation } from "./lifecycle.ts";

// Trusted launcher input only, naming the existing native host slot and temp
// parent. Neither field comes from renderer IPC or a read request.
export type NativeCodexReadSelection = Readonly<{
  hostId: "codex";
  trustedTemp: string;
}>;

// Copy only this optional launcher value, without invoking caller accessors.
// Go validates path semantics; this projection issues no Task/native authority.
export function copyNativeCodexReadLaunch(
  launch: object,
): NativeCodexReadSelection | undefined {
  const refuse = (): never => {
    throw new BridgeError("refused", "invalid_codex_read_launch");
  };
  const field = Object.getOwnPropertyDescriptor(launch, "codexRead");
  if (field === undefined) {
    if (Reflect.has(launch, "codexRead")) refuse();
    return undefined;
  }
  if (!Object.hasOwn(field, "value")) refuse();
  const value: unknown = field.value;
  if (value === undefined) return undefined;
  if (typeof value !== "object" || value === null) return refuse();
  const fields = Object.getOwnPropertyDescriptors(value);
  const keys = Reflect.ownKeys(fields);
  if (
    keys.length !== 2 ||
    !Object.hasOwn(fields, "hostId") ||
    !Object.hasOwn(fields, "trustedTemp") ||
    !Object.hasOwn(fields.hostId!, "value") ||
    !Object.hasOwn(fields.trustedTemp!, "value") ||
    fields.hostId!.value !== "codex" ||
    typeof fields.trustedTemp!.value !== "string"
  )
    return refuse();
  return Object.freeze({
    hostId: "codex",
    trustedTemp: fields.trustedTemp!.value as string,
  });
}

// A start that only checks the saved settings of a state directory.
export type SettingsCheck = Readonly<{ checkSettings: string }>;

// The engine opens the profile of the state directory itself, and names it in
// its handshake.
export interface NativeCoreLaunch {
  // The private directory holding the native profile, the live tasks and the
  // promotion lease.
  readonly stateDirectory: string;
  readonly home: string;
  readonly buildEnvironment?: "dev" | "preview" | "owner-preview" | undefined;
  readonly ownerId: string;
  // A replacement is pinned to the Computer last shown by its predecessor.
  readonly computerId?: string | undefined;
  readonly startupMode?: "normal" | "fresh";
  readonly previousHostDrainConfirmed?: boolean;
  readonly hostLifetimeId?: string;
  readonly childLaunchId?: string;
  readonly codexRead?: NativeCodexReadSelection;
  // Told just before the engine is spawned.
  readonly beforeSpawn?: () => void;
  // Told while the started engine says that its start still reads.
  readonly onStartReading?: () => void;
  // Produced by the independently verified packaged host. The private Go
  // decoder binds these bytes to this exact build/host/child launch, and drops
  // them for a profile without mutation storage.
  readonly shellMetadata?: Uint8Array;
  // The desktop launcher's two inherited pipes, the one to write first. The
  // engine gets them as its descriptors 4 and 5.
  readonly onLifecycleObservation?: (
    observation: BackendLifecycleObservation,
  ) => void;
  // Fires when the start is no longer wanted; see StartAbandoned.
  readonly abandon?: AbortSignal | undefined;
}

// Startup checks that need nothing but the launcher input. Their order
// relative to the other refusals in spawnCore is part of the contract.
export function refuseInvalidStartup(
  native: NativeCoreLaunch | undefined,
): void {
  if (
    native?.startupMode !== undefined &&
    native.startupMode !== "normal" &&
    native.startupMode !== "fresh"
  )
    throw new BridgeError("refused", "invalid_native_launch");
  if (
    native?.startupMode === "fresh" &&
    (!native.hostLifetimeId ||
      !native.childLaunchId ||
      (native.previousHostDrainConfirmed !== undefined &&
        native.previousHostDrainConfirmed !== false))
  )
    throw new BridgeError("refused", "invalid_recovery_launch");
}

// Shape of the native identifiers and paths, before anything is spawned.
export function refuseInvalidNative(native: NativeCoreLaunch): void {
  const id = safeIdentity;
  if (
    typeof native.stateDirectory !== "string" ||
    !isAbsolute(native.stateDirectory) ||
    typeof native.home !== "string" ||
    typeof native.ownerId !== "string" ||
    !id.test(native.ownerId) ||
    (native.computerId !== undefined &&
      (typeof native.computerId !== "string" || !id.test(native.computerId))) ||
    ((native.hostLifetimeId !== undefined ||
      native.childLaunchId !== undefined) &&
      (typeof native.hostLifetimeId !== "string" ||
        typeof native.childLaunchId !== "string" ||
        !id.test(native.hostLifetimeId) ||
        !id.test(native.childLaunchId)))
  )
    throw new BridgeError("refused", "invalid_native_launch");
}

// The native part of a start, or undefined for a settings check. One start is
// never both: a check would pass over the guards of a launch.
export function nativePart(
  start: NativeCoreLaunch | SettingsCheck,
): NativeCoreLaunch | undefined {
  if (!("checkSettings" in start)) return start;
  const fields = Reflect.ownKeys(start);
  if (fields.length !== 1 || fields[0] !== "checkSettings")
    throw new BridgeError("refused", "invalid_native_launch");
  return undefined;
}

// Arguments that name the state directory and the native identity.
export function nativeArguments(native: NativeCoreLaunch): string[] {
  const args = [
    "--state-directory",
    native.stateDirectory,
    "--owner",
    native.ownerId,
    ...(native.computerId === undefined
      ? []
      : ["--computer", native.computerId]),
    "--home",
    native.home,
  ];
  if (native.buildEnvironment !== undefined) {
    args.push("--build-environment", native.buildEnvironment);
    // Electron's home can differ from Node's on macOS. Other native
    // consumers still need the exact home paired with the shell metadata.
    if (native.buildEnvironment === "preview") {
      const account = homedir();
      if (account !== native.home) args.push("--account-home", account);
    }
  }
  if (native.hostLifetimeId !== undefined && native.childLaunchId !== undefined)
    args.push(
      "--host-lifetime",
      native.hostLifetimeId,
      "--child-launch",
      native.childLaunchId,
    );
  return args;
}

// Optional startup flags, appended after the native arguments.
export function startupArguments(
  native: NativeCoreLaunch | undefined,
  codexRead: NativeCodexReadSelection | undefined,
): string[] {
  const args: string[] = [];
  if (native?.startupMode !== undefined)
    args.push("--startup-mode", native.startupMode);
  if (native?.previousHostDrainConfirmed === true)
    args.push("--previous-host-drain-confirmed");
  if (codexRead)
    args.push(
      "--codex-read-host",
      codexRead.hostId,
      "--codex-read-temp",
      codexRead.trustedTemp,
    );
  return args;
}

// Private shell metadata, copied so the caller cannot change it after launch.
export function copyShellMetadata(
  native: NativeCoreLaunch | undefined,
): Buffer | undefined {
  if (native?.shellMetadata === undefined) return undefined;
  if (
    !(native.shellMetadata instanceof Uint8Array) ||
    native.shellMetadata.byteLength === 0 ||
    native.shellMetadata.byteLength > 256 * 1024 ||
    native.hostLifetimeId === undefined ||
    native.childLaunchId === undefined
  )
    throw new BridgeError("refused", "invalid_shell_launch_metadata");
  return Buffer.from(native.shellMetadata);
}

// One bounded end/write. A successful callback proves only local pipe delivery;
// the SAME child's subsequent handshake proves it accepted startup. Keep an error
// listener after settlement so a late error never becomes an unhandled exception.
export function writeShellMetadata(
  stream: Writable,
  bytes: Buffer,
  timeoutMs: number,
): Promise<void> {
  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (failed: boolean): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (failed)
        reject(
          new BridgeError("unavailable", "shell_metadata_delivery_failed"),
        );
      else resolve();
    };
    const timer = setTimeout(() => finish(true), timeoutMs);
    stream.on("error", () => finish(true));
    stream.once("close", () => finish(true));
    try {
      stream.end(bytes, (error?: Error | null) =>
        finish(error != null || stream.errored != null),
      );
    } catch {
      finish(true);
    }
  });
}
