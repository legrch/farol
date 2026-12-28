// The one sequence of a configuration command: admit it, prepare it, send it
// once, classify the reply, adopt what it proves and answer. What a kind
// prepares and adopts is its entity's: kinds.ts names whose.
import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
} from "../../../../src/pkg/product-settings/contract";
import { configurationEvidenceRevision } from "../command/revision";
import { type ConfigurationRequestOrder } from "./order";
import {
  classifyConfigurationResponse,
  configurationEffectOutcome,
  type ConfigurationTransport,
} from "../command/outcome";
import { takesAway } from "../computer/folder/withdraw";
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

// The owner closed a native dialog: their own choice, and nothing was done.
export const dismissedDialogs: ReadonlySet<string> = new Set([
  "CHATGPT_ATTACHMENT_PICKER_CANCELLED",
  "CODEX_HOST_PICKER_CANCELLED",
  "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
  "SUPPORT_EXPORT_CANCELLED",
  "TUNNEL_CLIENT_PICKER_CANCELLED",
  "WORKSPACE_FILE_PICKER_CANCELLED",
  "WORKSPACE_PICKER_CANCELLED",
]);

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
  return {
    id: intention,
    state: configurationEffectOutcome(outcome),
    code: result.ok
      ? (result.caveat ??
        (result.evidence?.kind === "chatgpt.deep-test-result"
          ? result.evidence.code
          : null))
      : result.error,
    ...(!result.ok && dismissedDialogs.has(result.error)
      ? { cancelled: true as const }
      : {}),
    ...(result.connectorSetup ? { connectorSetup: result.connectorSetup } : {}),
    ...(result.ok && result.evidence ? carries?.(result.evidence) : {}),
    ...(!result.ok && result.connectorAttempt
      ? { connectorAttempt: result.connectorAttempt }
      : {}),
    ...(!result.ok && result.retryAtMillis
      ? { retryAtMillis: result.retryAtMillis }
      : {}),
  };
}

export type ConfigurePorts = Readonly<{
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
    if (overUnknown) dispatch.release(intention);
    const sent = dispatch.send(
      intention,
      command,
      () => send(command, intention, steps),
      { operationId: steps.operationId },
    );
    if (steps.overtakes) dispatch.stopOver(steps.overtakes, sent);
    if (steps.answered)
      void sent.then((result) => {
        const change = steps.answered?.(result, snapshot());
        if (change) patch(change);
      });
    if (!overUnknown) return sent;
    // A refusal is shown as it is and says nothing of the answer that was lost.
    return sent.then((result) => {
      if (result.state === "refused")
        patch(intentPatch(snapshot(), intention, earlier));
      return result;
    });
  };
}
