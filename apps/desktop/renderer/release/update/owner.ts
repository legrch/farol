// The shell's side of the panel: what it publishes, and the intents it runs.
import {
  UpdatesCommandSchema,
  type UpdatesOwnerAPI,
  type UpdatesProjection,
} from "../../../ipc/release/updates";
import { updateOutcomeUnresolved } from "../../../../../src/modules/release/contract/installed";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { WindowController } from "../../../../../src/ui/renderer/controller";
import {
  automaticUpdateAvailable,
  automaticUpdateEnabled,
  confirmedRestartAllowed,
  updateCheckAllowed,
} from "./model";

/** Attach once to the existing shell owner, outside React's mount lifecycle. */
export function attachUpdatesOwner(
  controller: WindowController,
  api: UpdatesOwnerAPI,
): () => void {
  const publish = () =>
    api.publishUpdates?.(projectUpdates(controller.getSnapshot()));
  const unsubscribe = controller.subscribe(publish);
  let lastSequence = 0;
  let disposed = false;
  const stopCommands = api.onUpdatesCommand?.((value) => {
    const parsed = UpdatesCommandSchema.safeParse(value);
    if (disposed || !parsed.success || parsed.data.sequence <= lastSequence)
      return;
    const { sequence, intent } = parsed.data;
    lastSequence = sequence;
    void (async () => {
      // A newer projection may have withdrawn permission since the panel clicked.
      if (projectUpdates(controller.getSnapshot()).allowed[intent.kind]) {
        if (intent.kind === "automatic")
          await controller.setAutomaticDownloads(intent.enabled);
        else if (intent.kind === "recovery")
          controller.overlay("update-recovery");
        else
          await controller.update(
            intent.kind,
            intent.kind === "restart-confirmed"
              ? intent.version
              : intent.kind === "download" ||
                  intent.kind === "skip" ||
                  intent.kind === "later"
                ? intent.offer
                : undefined,
          );
      }
      if (!disposed) {
        publish();
        api.settleUpdates?.({ sequence });
      }
    })().catch(() => {
      // An unclassified relay outcome stays pending in the host. Never replay.
    });
  });
  publish();
  return () => {
    disposed = true;
    unsubscribe();
    stopCommands?.();
  };
}

/** Select only updater facts; no settings, activity, tasks or transcript leaves the shell. */
export function projectUpdates(snapshot: WindowSnapshot): UpdatesProjection {
  const update = snapshot.update;
  const intents = [
    "update",
    "update-notice",
    "update-automatic-downloads",
    "update-install-on-quit",
  ].map((key) => snapshot.intents[key]);
  const unknown =
    intents.some((intent) => intent?.state === "unknown") ||
    (update.phase === "failed" && updateOutcomeUnresolved(update.code));
  const pending = intents.some((intent) => intent?.state === "pending");
  const current =
    snapshot.status === "current" &&
    !unknown &&
    !pending &&
    update.phase !== "applying";
  const release = update.phase === "available" || update.phase === "ready";
  return {
    update,
    installedVersion: snapshot.installedVersion?.version ?? null,
    outcome: unknown
      ? "unknown"
      : pending
        ? "pending"
        : (snapshot.intents.update?.state ?? null),
    automaticEnabled: automaticUpdateEnabled(update),
    allowed: {
      check:
        current &&
        snapshot.environment === "preview" &&
        snapshot.runtime === "ready" &&
        updateCheckAllowed(update),
      download: current && update.phase === "available" && !!update.offer,
      skip: current && update.phase === "available" && !!update.offer,
      later: current && release && !!update.offer && !update.deferred,
      "restart-confirmed": current && confirmedRestartAllowed(update),
      automatic: current && automaticUpdateAvailable(snapshot),
      // Recovery remains owned by the existing shell surface and its guards.
      recovery: update.phase !== "applying",
    },
  };
}
