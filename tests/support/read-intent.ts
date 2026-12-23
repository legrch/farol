import { randomUUID } from "node:crypto";
import type { GoComputerAuthority } from "../../apps/desktop/core/authority";
import type { DesktopGoCore } from "../../apps/desktop/core/host";
import { BridgeError, type Client } from "../../apps/desktop/bridge/client";
import { ComputerBridge } from "../../apps/desktop/bridge/computer";
import { askOnce } from "../../apps/desktop/bridge/operation";
import type {
  ChatComputerAdmissionResponse,
  Json,
} from "../../apps/desktop/bridge/wire";

// Test-only. One file read under a fresh read intent, over the host's own pipe
// and publication, so that a test sees the bytes. The product never shows them
// to the desktop: chat.readonly.prepare reads inside Go.
export async function readForIntent(
  host: DesktopGoCore,
  taskId: string,
  workspaceId: string,
  relativePath: string,
) {
  const { authority, client, sessionId } = host as unknown as {
    authority: GoComputerAuthority;
    client: Client;
    sessionId: string;
  };
  await host.publishCurrent();
  const answer = await authority.spend((publication) =>
    askOnce<ChatComputerAdmissionResponse>(client, {
      method: "chat.turn",
      shape: "ChatComputerAdmissionRequest",
      body: {
        sessionId,
        taskId,
        turnId: randomUUID(),
        workspaceIds: [workspaceId],
        publication,
      } as unknown as Json,
      answerShape: "ChatComputerAdmissionResponse",
      parse: (data) => data as ChatComputerAdmissionResponse,
      effect: true,
      failed: "read_intent_failed",
    }),
  );
  if (answer.status !== "done")
    throw new BridgeError(answer.status, answer.code);
  const admission = answer.value;
  const result = await new ComputerBridge(client).read(
    {
      ownerId: admission.ownerId,
      sessionId: admission.sessionId,
      taskId: admission.taskId,
      taskEpoch: admission.taskEpoch,
      participantId: admission.participantId,
      turnId: admission.turnId,
      generation: admission.generation,
      callId: randomUUID(),
      workspaceId,
      relativePath,
    },
    { requestId: randomUUID(), context: client.verifiedContext },
  );
  return { admission, result };
}
