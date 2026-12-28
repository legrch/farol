// The facade's update names, each to its operation. No rule lives here.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { UpdateAction } from "./model";
import { setAutomaticDownloads } from "./automatic";
import { check, checkOnOpen, createOpenCheck } from "./check";
import { offer } from "./offer";
import { setInstallOnQuitPreference } from "./quit";
import { restart } from "./restart";
import { seen } from "./seen";
import type { UpdateIntentPorts } from "./send";

export type UpdateIntents = Readonly<{
  update: (action: UpdateAction, noticeKey?: string) => Promise<Intent>;
  setAutomaticDownloads: (enabled: boolean) => Promise<Intent>;
  /** `facade` is the controller itself: the setter must be one it exposes. */
  setInstallOnQuitPreference: (
    enabled: boolean,
    facade: RendererFacade,
  ) => Promise<Intent>;
  /** Check when an Updates surface opens, unless an effect is retained. */
  checkOnOpen: () => Promise<Intent> | undefined;
  /** The Updates surface opened: check now, or once boot has finished. */
  requestCheckOnOpen: (booting: boolean) => void;
  /** Boot finished: run the check an earlier open requested, unless disposed. */
  settlePendingCheck: (disposed: boolean) => Promise<void>;
}>;

export function createUpdateIntents(ports: UpdateIntentPorts): UpdateIntents {
  function update(action: UpdateAction, noticeKey?: string): Promise<Intent> {
    switch (action) {
      case "check":
        return check(ports);
      case "download":
      case "skip":
      case "later":
        return offer(ports, action, noticeKey);
      case "restart":
      case "restart-confirmed":
        return restart(ports, action, noticeKey);
      case "notice-seen":
        return seen(ports, noticeKey);
    }
  }
  return {
    update,
    setAutomaticDownloads: (enabled) => setAutomaticDownloads(ports, enabled),
    setInstallOnQuitPreference: (enabled, facade) =>
      setInstallOnQuitPreference(ports, enabled, facade),
    checkOnOpen: () => checkOnOpen(ports),
    ...createOpenCheck(ports),
  };
}
