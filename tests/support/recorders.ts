// What the recorders of the desktop's own code need of the settings beside the
// real core. It stands where the bridge stands: the core has no hook for a
// write that fails or an answer lost after a write.
import fs from "node:fs/promises";

import type { SettingsReply } from "../../apps/desktop/engine/bridge/computer/settings";

/** One fault of the next write, put around every write the desktop asks for. */
export class SettingsFaults {
  /** The next write is not made. */
  save = false;
  /** The next write that is made is not heard of. */
  readback = false;

  constructor(readonly file: string) {}

  clear(): void {
    this.save = this.readback = false;
  }

  readonly around = async (
    send: () => Promise<SettingsReply>,
  ): Promise<SettingsReply> => {
    if (this.save) {
      this.save = false;
      return { status: "refused", code: "SETTINGS_WRITE_FAILED" };
    }
    if (!this.readback) return send();
    const before = await fs.readFile(this.file, "utf8");
    const reply = await send();
    // A change that wrote nothing has no readback to lose.
    if (before === (await fs.readFile(this.file, "utf8"))) return reply;
    this.readback = false;
    return { status: "unknown" };
  };
}
