import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";
import type { Intent } from "../../contract/intent";
import type { PreloadApi } from "../../contract/preload";
import type { WindowSnapshot } from "../../contract/snapshot";

type TimerHandle = ReturnType<typeof setTimeout>;

/** What the sign-in observation reads and writes; the controller owns each. */
export type SignInPorts = Readonly<{
  /** The one bridge call an observation makes. */
  api: Pick<PreloadApi, "configure">;
  /** The live window snapshot, read again at every decision. */
  snapshot: () => WindowSnapshot;
  /** The controller's patch: publishes and applies its own retirement rules. */
  patch: (value: Partial<WindowSnapshot>) => void;
  /** The controller's `configure`, used for the one automatic verification. */
  configure: (
    command: ProductConfigurationCommand,
    intention: string,
  ) => Promise<Intent>;
  /** Timers and the monotonic clock the 2.5 s deadline is measured against. */
  timers: Readonly<{
    set: (run: () => void, ms: number) => TimerHandle;
    clear: (handle: TimerHandle) => void;
    now: () => number;
  }>;
  /**
   * The shared navigation revision. It is a getter on the controller's single
   * counter, never a copy, so a return attempt is fenced by every navigation.
   */
  navigationRevision: () => number;
  /** The controller's lifecycle flags, read again at every decision. */
  lifecycle: Readonly<{ disposed: () => boolean; booting: () => boolean }>;
  /** Setup effects the controller owns and the observation only triggers. */
  effects: Readonly<{ returnToSetup: () => void; completeSetup: () => void }>;
}>;
