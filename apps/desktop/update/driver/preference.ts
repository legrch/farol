// The owner's two choices, to update by itself and to install on Quit: how one
// is written, one at a time, and what is known of it afterwards.
import type {
  AutomaticUpdatePreference,
  AutomaticUpdatePreferenceResult,
  InstallOnQuitPreference,
  InstallOnQuitPreferenceResult,
} from "../../../../src/modules/release/contract/updater";
import {
  validate,
  type Json,
  type ReleaseUpdatePreference,
} from "../../bridge/wire.ts";
import type { Commands } from "./command.ts";
import { RESTART_REQUIRED, type Lifetime } from "./lifetime.ts";
import { automaticChoice, quiet, quitChoice } from "./view.ts";
import type { Watch } from "./watch.ts";

export class Preferences {
  constructor(
    private readonly life: Lifetime,
    private readonly commands: Commands,
    private readonly watch: Watch,
  ) {}

  setAutomatic(
    enabled: boolean,
    scope?: "download-and-install",
  ): Promise<AutomaticUpdatePreferenceResult> {
    const refused = (code: string) =>
      Promise.resolve({ status: "refused", code } as const);
    if (this.life.refuses()) return refused(RESTART_REQUIRED);
    if (this.life.automatic.status === "unknown")
      return Promise.resolve({
        status: "unknown",
        code: this.life.automatic.code,
      });
    if (
      typeof enabled !== "boolean" ||
      (scope !== undefined && scope !== "download-and-install")
    )
      return refused("UPDATE_AUTOMATIC_PREFERENCE_INVALID");
    if (!this.life.usable() || this.life.writing)
      return refused("UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE");
    return this.write<AutomaticUpdatePreferenceResult>(
      "automatic",
      { enabled, ...(scope ? { scope } : {}) },
      {
        unavailable: "UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE",
        unknown: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      },
      () => this.life.automatic,
    );
  }

  setOnQuit(enabled: boolean): Promise<InstallOnQuitPreferenceResult> {
    const refused = (code: string) =>
      Promise.resolve({ status: "refused", code } as const);
    if (this.life.refuses()) return refused(RESTART_REQUIRED);
    if (this.life.onQuit.status === "unknown")
      return Promise.resolve({
        status: "unknown",
        code: this.life.onQuit.code,
      });
    if (typeof enabled !== "boolean")
      return refused("UPDATE_QUIT_PREFERENCE_INVALID");
    if (!this.life.usable() || this.life.writing)
      return refused("UPDATE_QUIT_PREFERENCE_UNAVAILABLE");
    return this.write<InstallOnQuitPreferenceResult>(
      "onquit",
      { enabled },
      {
        unavailable: "UPDATE_QUIT_PREFERENCE_UNAVAILABLE",
        unknown: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
      },
      () => this.life.onQuit,
    );
  }

  private async write<
    T extends AutomaticUpdatePreferenceResult | InstallOnQuitPreferenceResult,
  >(
    method: "automatic" | "onquit",
    fields: Readonly<Record<string, Json>>,
    codes: Readonly<{ unavailable: string; unknown: string }>,
    held: () => AutomaticUpdatePreference | InstallOnQuitPreference,
  ): Promise<T> {
    this.life.writing = true;
    this.life.commands++;
    this.life.moved();
    const result = (value: object) => value as T;
    const settled = (
      choice: AutomaticUpdatePreference | InstallOnQuitPreference | null,
    ): T => {
      if (choice?.status === "confirmed") return result(choice);
      if (choice)
        return result({
          status: choice.status === "unknown" ? "unknown" : "refused",
          code: choice.code,
        });
      return result({ status: "unknown", code: codes.unknown });
    };
    try {
      const reply = await this.commands.inOrder(() =>
        this.commands.command(method, fields),
      );
      if (reply.kind === "pending") {
        await this.watch.until(quiet);
        return settled(this.life.lost ? null : held());
      }
      if (
        reply.kind === "busy" ||
        reply.kind === "refused" ||
        (reply.kind === "unavailable" && reply.code === "update_closed")
      )
        return result({ status: "refused", code: codes.unavailable });
      if (
        reply.kind !== "ok" ||
        !validate("ReleaseUpdatePreference", reply.data)
      )
        return settled(null);
      const written = reply.data as ReleaseUpdatePreference;
      if (written.status !== "confirmed")
        return result({
          status: written.status === "unknown" ? "unknown" : "refused",
          code: written.code ?? "",
        });
      return settled(
        method === "automatic" ? automaticChoice(written) : quitChoice(written),
      );
    } finally {
      this.life.writing = false;
      this.life.commands--;
      await this.watch.refresh();
    }
  }
}
