import { isDeepStrictEqual } from "node:util";
import type { ChatGptRoute } from "../../chatgpt/route";
import type { ProductConfigurationService } from "../../settings/product";
import type { PendingChatGptReadonlyTask } from "../../settings/conversation";
import type { DesktopGoCore } from "../../engine/host";
import { taskFacts } from "../preview/facts";
import type { PreparedTasks } from "../preview/prepared";

// Whether the account may be asked about for a pending read-only task. Only the
// desktop knows that it is the same preview, on the same route and core, and
// that the settings did not change under the question; Go compares the settings
// with what it held, and its ten minutes. Every owner is read when the check
// runs, never when it is built.

export type ReadonlyAccountPorts = Readonly<{
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  pendingTask: () => PendingChatGptReadonlyTask | null;
  chatGptRoute: () => ChatGptRoute | null;
  desktopGoCore: () => DesktopGoCore | null;
  preparedTasks: Pick<PreparedTasks, "current">;
  buildId: string;
}>;

export function readonlyAccountCurrent(
  ports: ReadonlyAccountPorts,
): (
  pending: PendingChatGptReadonlyTask,
  route: ChatGptRoute,
  core: DesktopGoCore,
) => Promise<boolean> {
  return async (pending, route, core) => {
    const here = () =>
      ports.pendingTask() === pending &&
      ports.chatGptRoute() === route &&
      ports.desktopGoCore() === core;
    if (!here()) return false;
    const facts = () =>
      taskFacts(ports.configuration()?.snapshot(), ports.buildId);
    const held = facts();
    const answer = await ports.preparedTasks.current({
      kind: "readonly",
      operationId: pending.operationId,
      facts: held,
    });
    return (
      here() &&
      isDeepStrictEqual(held, facts()) &&
      answer.status === "done" &&
      answer.value.confirmable
    );
  };
}
