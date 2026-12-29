import type { ChatGptRoute } from "../chatgpt/route";
import type {
  ChatGptReadonlyTaskResult,
  ChatGptSubmissionResult,
} from "../chatgpt/turn/result";
import type { ProductConfigurationService } from "../configuration/product";
import type { DesktopAdmission } from "../host/admission";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import { selectedConnectorApp } from "../ipc/configuration/selected";

// Ping is a plain send, as if the owner typed it by hand: a new ordinary chat,
// the Farol app, one text and one click. It ends at the click. It reads no
// answer, keeps no receipt and gives no verdict, and it never sends again by
// itself.

export const PING_PROMPT = "farol test";

const refusals = ProductConfigurationResultSchema.options[1].shape.error;

// A code the window has no word for says only that nothing could be sent.
function refusal(code: string | null) {
  const known = refusals.safeParse(code);
  return known.success ? known.data : "CHATGPT_SUBMIT_UNAVAILABLE";
}

type PingRoute = Pick<
  ChatGptRoute,
  "open" | "composerHoldsContent" | "openOrdinaryChat" | "runReadonlyTask"
>;

export type ConnectorPingPorts = Readonly<{
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  chatGptRoute: () => PingRoute | null;
  desktopAdmission: Pick<
    DesktopAdmission,
    "occupied" | "closed" | "reserveAdmitted"
  >;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  embeddedBrowserEnabled: () => boolean;
}>;

export function createConnectorPing(ports: ConnectorPingPorts) {
  const {
    configuration,
    chatGptRoute,
    desktopAdmission,
    configurationFailure,
    embeddedBrowserEnabled,
  } = ports;

  async function send(): Promise<ProductConfigurationResult> {
    const config = configuration();
    const snapshot = config?.snapshot();
    if (!config || snapshot?.status !== "ready")
      return configurationFailure("SETTINGS_UNAVAILABLE");
    // Always the home route, never the route of a task.
    const route = embeddedBrowserEnabled() ? chatGptRoute() : null;
    if (!route || (await route.open()).status !== "opened")
      return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
    const appName = selectedConnectorApp(
      snapshot.settings.connectors.secureMcp,
    );
    if (appName === null)
      return configurationFailure("CONNECTOR_APP_TARGET_REQUIRED");
    // The owner's draft is never left behind, typed over or sent.
    if (await route.composerHoldsContent(appName))
      return configurationFailure("CHATGPT_COMPOSER_DRAFT_PRESENT");
    if ((await route.openOrdinaryChat()).status !== "opened")
      return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
    let sent: ChatGptReadonlyTaskResult | ChatGptSubmissionResult;
    try {
      sent = await route.runReadonlyTask(
        PING_PROMPT,
        [],
        {
          ping: true,
          beforeSend: () =>
            !desktopAdmission.closed() && chatGptRoute() === route,
        },
        "ordinary",
        { name: appName },
      );
    } catch {
      // Nothing says whether the click left.
      return configurationFailure("CONNECTION_CHECK_OUTCOME_UNKNOWN");
    }
    if (sent.state === "outcome_unknown")
      return configurationFailure("CONNECTION_CHECK_OUTCOME_UNKNOWN");
    if (sent.state !== "send_requested")
      return configurationFailure(refusal(sent.code));
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: config.snapshot(),
    });
  }

  async function once(): Promise<ProductConfigurationResult> {
    if (desktopAdmission.occupied("chatgpt-task"))
      return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
    const admission = desktopAdmission.reserveAdmitted("chatgpt-task");
    try {
      // Go holds tasks off while it stops the connector: nothing is sent then.
      const refused = await admission.refusal();
      if (refused) return configurationFailure(refused);
      return await send();
    } finally {
      admission.release();
    }
  }

  // One press sends at most once, however often its command arrives.
  const pressed = new Map<string, Promise<ProductConfigurationResult>>();
  function ping(operationId: string): Promise<ProductConfigurationResult> {
    const running = pressed.get(operationId) ?? once();
    pressed.set(operationId, running);
    return running;
  }

  return { ping };
}
