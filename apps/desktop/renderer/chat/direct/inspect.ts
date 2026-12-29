import type { RendererFacade } from "../../contract/facade";
import { submit } from "../submit";
import type { Outcome } from "../conversation/model";
import { fenced, inspectAttempt, inspectPrefix } from "./model";

/** Asks once which ChatGPT account is open. */
export async function inspect(
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> {
  const before = facade.getSnapshot();
  if (fenced(before) || before.directChatPreview || inspectAttempt(before))
    return { kind: "skipped" };
  sending();
  const operationId = crypto.randomUUID();
  return submit(() =>
    facade.configure(
      { kind: "chatgpt.inspect-chat-account", operationId },
      `${inspectPrefix}${operationId}`,
    ),
  );
}
