// The one sequence of a configuration command: admit it, prepare it, send it
// once, classify the reply, adopt what it proves and answer. What a kind
// prepares and adopts is its entity's: kinds.ts names whose.
import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
} from "../../ipc/configuration/contract";
import { FLOW_STOP_INTENT, replacementStop } from "../command/feedback/stop";
import { configurationEvidenceRevision } from "../command/dispatch/revision";
import { type ConfigurationRequestOrder } from "./order";
import {
  classifyConfigurationResponse,
  type ConfigurationTransport,
} from "../command/outcome";
import { checkOnly, takesAway } from "../computer/folder/withdraw";
import type { Intent } from "../contract/intent";
import type { PreloadApi } from "../contract/preload";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change } from "../kit/change";
import { outcomeUnknown, refused } from "../kit/intent";
import type { Answer, Answered, Begin, Step, Steps } from "../kit/steps";
import type { Dispatch } from "./dispatch";
import type { Kinds } from "./kinds";
import { intentPatch } from "./latch";
import type { Readback } from "./readback";

export { dismissedDialogs } from "../../ipc/configuration/result";

/**
 * The intent an answered reply settles to. A valid refusal can still describe
 * an effect whose acknowledgement was lost, so the state comes from the
 * outcome classifier, not from `ok`.
 */
export function configurationIntent(
  intention: string,
  outcome: Answered,
  carries?: Steps["carries"],
): Intent {
  const result = outcome.result;
  const addLimit =
    !result.ok &&
    result.error === "WORKSPACE_LIMIT_REACHED" &&
    result.snapshot.status === "ready"
      ? result.snapshot.folderSet?.addLimit
      : undefined;
  return {
    id: intention,
    state: outcome.effect === "skipped" ? "refused" : outcome.effect,
    code: result.ok ? (result.caveat ?? null) : result.error,
    ...(outcome.effect === "skipped" ? { cancelled: true as const } : {}),
    ...(addLimit !== undefined ? { addLimit } : {}),
    ...(result.guide ? { guide: result.guide } : {}),
    ...(result.connectorSetup ? { connectorSetup: result.connectorSetup } : {}),
    ...(result.ok && result.evidence ? carries?.(result.evidence) : {}),
    ...(!result.ok && result.connectorAttempt
      ? { connectorAttempt: result.connectorAttempt }
      : {}),
    ...(!result.ok && outcome.effect === "refused" && result.retryAtMillis
      ? { retryAtMillis: result.retryAtMillis }
      : {}),
  };
}

type ConfigurePorts = Readonly<{
  api: Pick<PreloadApi, "configure">;
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  /** The one order of the requests that bring settings back. */
  order: ConfigurationRequestOrder;
  dispatch: Dispatch;
  adoptConfiguration: Readback["adoptConfiguration"];
  kinds: Kinds;
}>;

export function createConfigure(
  ports: ConfigurePorts,
): RendererFacade["configure"] {
  const { api, snapshot, patch, dispatch } = ports;

  /** Publishes what a step brings; the intent it ends the command with, if any. */
  function take(step: Step | undefined): Intent | null {
    if (step?.change) patch(step.change);
    return step?.ends ?? null;
  }

  async function send(
    command: ProductConfigurationCommand,
    intention: string,
    steps: Steps,
  ): Promise<Intent> {
    const refusal = take(steps.prepare?.(snapshot()));
    if (refusal) return refusal;
    const before = snapshot();
    if (
      command.kind === "computer.guide-folder" &&
      !command.observe &&
      before.configuration?.status === "ready" &&
      before.configuration.settings.setup.computer.outcomeUnknown &&
      !checkOnly(command) &&
      !takesAway(command)
    )
      return refused(intention, "AUTHORITY_CHANGE_IN_PROGRESS");
    const order = ports.order.begin();
    // The reply is adopted in the step that receives it. Another await here
    // would let a read that begins meanwhile count as asked before it.
    let transport: ConfigurationTransport;
    try {
      transport = { settled: "fulfilled", value: await api.configure(command) };
    } catch {
      transport = { settled: "rejected" };
    }
    const outcome = classifyConfigurationResponse(transport);
    if (outcome.kind === "unconfirmed") return outcomeUnknown(intention);
    const result = outcome.result;
    if (command.kind === "computer.guide-folder") {
      if (
        (result.ok || result.guide) &&
        result.guide?.operationId !== command.operationId
      )
        return outcomeUnknown(intention);
    } else if (result.guide) return outcomeUnknown(intention);
    const preview = !result.ok && result.readPreview;
    if (
      preview &&
      (command.kind !== "chatgpt.submit-readonly-task" ||
        command.operationId !== preview.operationId ||
        command.attemptId !== preview.attemptId ||
        before.readPreview?.value.operationId !== preview.operationId ||
        before.readPreview.value.account?.state !== "approved" ||
        snapshot().readPreview !== before.readPreview)
    )
      return outcomeUnknown(intention);
    const evidence = result.ok ? result.evidence : undefined;
    const answer = (revision: number | null = null): Answer => ({
      before,
      now: snapshot(),
      outcome,
      evidence,
      revision,
      latest: ports.order.isLatest(order),
    });
    const unconfirmed = steps.confirm?.(answer());
    if (unconfirmed) return unconfirmed;
    ports.adoptConfiguration(result.snapshot, order);
    const delivery = steps.deliver?.(answer());
    if (delivery) patch(delivery);
    const { configuration } = snapshot();
    const revision = configuration
      ? configurationEvidenceRevision(
          configuration,
          result.snapshot,
          ports.order.isLatest(order),
        )
      : null;
    if (evidence && revision !== null)
      patch({ evidence: { revision, value: evidence } });
    if (result.ok) {
      const lost = take(steps.adopt?.(answer(revision)));
      if (lost) return lost;
    }
    const intent = configurationIntent(intention, outcome, steps.carries);
    if (preview && before.readPreview) {
      const { prepareIntention } = before.readPreview;
      if (
        preview.next === "dropped" &&
        snapshot().readPreview === before.readPreview
      )
        patch({ readPreview: null });
      return { ...intent, readPreview: { ...preview, prepareIntention } };
    }
    if (intent.guide?.step === "stop" && intent.state === "unknown") {
      const current = snapshot();
      patch(
        intentPatch(current, FLOW_STOP_INTENT, {
          ...intent,
          id: FLOW_STOP_INTENT,
        }),
      );
    }
    return take(steps.settle?.(answer(revision), intent)) ?? intent;
  }

  return function configure(value, intention) {
    // Capture validated values before digest/transport awaits. Caller mutation
    // must not change the original operation or its receipt correlation.
    const parsed = ProductConfigurationCommandSchema.safeParse(value);
    if (!parsed.success)
      return Promise.resolve(refused(intention, "SETTINGS_INPUT_INVALID"));
    const command = parsed.data;
    const begin = ports.kinds[command.kind] as
      Begin<ProductConfigurationCommand> | undefined;
    const steps = begin?.(command, intention, snapshot()) ?? {};
    if (steps.instead) return steps.instead();
    // Taking access away is sent again over a lost answer: the latch that
    // holds what gives access does not hold it.
    const earlier = snapshot().intents[intention];
    const overUnknown = takesAway(command) && earlier?.state === "unknown";
    // A withdrawal may have its own lost reply. Keep both operation IDs
    // independently observable even when the owner chose the same folder.
    if (
      command.kind === "computer.guide-folder" &&
      ((overUnknown && earlier.guideOperationId && !earlier.savedValueRead) ||
        (earlier?.state === "pending" && takesAway(command)))
    ) {
      intention = `${intention}:${command.operationId}`;
    } else if (overUnknown) dispatch.release(intention);
    const sent = dispatch.send(
      intention,
      command,
      async () => {
        const result = await send(command, intention, steps);
        if (command.kind !== "computer.guide-folder" || command.observe)
          return result;
        return {
          ...result,
          guideCheckOnly: checkOnly(command),
          ...(result.state === "unknown" && {
            guideOperationId: command.operationId,
          }),
        };
      },
      {
        operationId:
          command.kind === "computer.guide-folder"
            ? command.operationId
            : steps.operationId,
      },
    );
    if (steps.overtakes) dispatch.stopOver(steps.overtakes, sent);
    // A confirmed Disconnect also settles earlier guide and replacement Stops.
    // Unknown writes and checks keep their own latches.
    if (command.kind === "connector.stop" && !command.resume)
      void sent.then((result) => {
        if (result.state !== "applied") return;
        const intents = { ...snapshot().intents };
        let cleared = false;
        for (const [key, intent] of Object.entries(intents)) {
          if (
            !replacementStop(intent) &&
            (intent.state !== "unknown" || intent.guide?.step !== "stop")
          )
            continue;
          dispatch.release(key);
          delete intents[key];
          cleared = true;
        }
        if (cleared) patch({ intents });
      });
    if (steps.answered)
      void sent.then((result) => {
        const change = steps.answered?.(result, snapshot());
        if (change) patch(change);
      });
    if (!overUnknown || command.kind === "computer.guide-folder") return sent;
    // A refusal is shown as it is and says nothing of the answer that was lost.
    return sent.then((result) => {
      if (result.state === "refused")
        patch(intentPatch(snapshot(), intention, earlier));
      return result;
    });
  };
}
