// One lifetime of the installed updater, as every part of the driver sees it:
// what the engine last showed, what was asked of the ports and is not settled,
// and how the lifetime ends. The parts read it live and keep no copy of it.
import type { NormalQuitUpdateState } from "../../../../src/modules/release/contract/installed";
import type {
  AutomaticUpdatePreference,
  InstallOnQuitPreference,
  InstalledUpdaterPorts,
  UpdateView,
} from "../../../../src/modules/release/contract/updater";
import type { Kind } from "./answer.ts";

export const RESTART_REQUIRED = "UPDATE_RESTART_REQUIRED";

export type Refusal = Readonly<{ ok: false; code: string; retryAt: number }>;

export class Lifetime {
  view: UpdateView = { phase: "idle", checkedAt: null };
  automatic: AutomaticUpdatePreference;
  onQuit: InstallOnQuitPreference;
  safe = false;
  // Counts what can move Go, so an older observation is not taken for now.
  activity = 0;
  publications = 0;
  started = false;
  initialized = false;
  closed = false;
  // The close has ended, however it ended.
  ended = false;
  lost = false;
  noticeTimedOut = false;
  handedOff = false;
  // Lost with nothing unknown: there is nothing left to wait for.
  restartRequired = false;
  // As above, and nothing that only the lost core knew would be forgotten.
  succeeds = false;
  // Later was chosen for a ready package, which no record holds.
  postponed = false;
  // The last limit a search or a download met. Go holds every request until its
  // end, and a successor's Go learns it from the same refusal.
  limit: Refusal | null = null;
  writing = false;
  commands = 0;
  readonly taken = new Set<string>();
  // Taken and not yet acknowledged as answered.
  readonly held = new Map<string, Kind>();
  // Answered, and not yet seen in a published or observed view.
  readonly unshown = new Set<Kind>();
  readonly running = new Set<Promise<void>>();
  quit: NormalQuitUpdateState = { status: "idle" };
  servingNow = false;
  readonly serving: Promise<void>;
  readonly serve: () => void;
  private cancelled = false;

  constructor(readonly ports: InstalledUpdaterPorts) {
    this.automatic = ports.readAutomaticUpdatePreference
      ? {
          status: "blocked",
          enabled: false,
          code: "UPDATE_AUTOMATIC_PREFERENCE_NOT_LOADED",
        }
      : { status: "confirmed", enabled: false };
    this.onQuit = ports.readInstallOnQuitPreference
      ? {
          status: "blocked",
          enabled: false,
          code: "UPDATE_QUIT_PREFERENCE_NOT_LOADED",
        }
      : {
          status: "confirmed",
          scope: "install-on-normal-quit",
          enabled: false,
        };
    let serve!: () => void;
    this.serving = new Promise((resolve) => {
      serve = resolve;
    });
    this.serve = () => {
      this.servingNow = true;
      serve();
    };
  }

  snapshot(): UpdateView {
    return {
      ...this.view,
      ...(this.ports.readAutomaticUpdatePreference
        ? { automaticUpdatePreference: this.automatic }
        : {}),
      ...(this.ports.readInstallOnQuitPreference
        ? { installOnQuitPreference: this.onQuit }
        : {}),
    };
  }

  isClosing(): boolean {
    return this.closed || this.quit.status !== "idle";
  }

  usable(): boolean {
    return this.initialized && !this.lost && !this.isClosing();
  }

  // Nothing takes a command any more. A Quit has its own answer.
  refuses(): boolean {
    return this.lost && !this.isClosing();
  }

  moved(): void {
    this.activity++;
    this.safe = false;
  }

  cancel(): void {
    if (this.cancelled) return;
    this.cancelled = true;
    try {
      this.ports.cancelPending();
    } catch {
      /* Cancellation is a request; what runs still settles. */
    }
  }
}
