import { AccountObservationConfirmation } from "./confirmation.ts";
import { BridgeError } from "../../engine/bridge/errors.ts";
import type { LedgerAnswer } from "../../engine/bridge/chat/operation.ts";
import type { ChatReadonlyApprove, Empty } from "../../engine/bridge/wire.ts";
import type { BoundChatGptAccountObservation } from "./observation.ts";

type ReadAccountConfirmationView = Readonly<{
  confirmationId: string;
  state: "observed" | "approved";
}>;

// Correlates an explicit UI confirmation with the exact browser observation and
// original transport attempt. This object grants no account authority: only the
// Go approval RPC can mint that grant, and Go rechecks it at actual Send.
export class ReadAccountConfirmation {
  private readonly confirmation: AccountObservationConfirmation<null>;
  private observed: ReadAccountConfirmationView | null = null;
  private approved = false;

  constructor(
    input: Readonly<{
      current(): boolean | Promise<boolean>;
      read(): Promise<BoundChatGptAccountObservation | null>;
      approve(
        request: Omit<ChatReadonlyApprove, "operationId">,
      ): Promise<LedgerAnswer<Empty>>;
    }>,
  ) {
    this.confirmation = new AccountObservationConfirmation({
      current: () => input.current(),
      read: () => input.read(),
      commit: async (request) => {
        const answer = await input.approve(request);
        if (answer.status !== "done")
          throw new BridgeError(answer.status, answer.code);
        return null;
      },
    });
  }

  projection(): ReadAccountConfirmationView | null {
    return this.observed
      ? {
          confirmationId: this.observed.confirmationId,
          state: this.approved ? "approved" : "observed",
        }
      : null;
  }

  async inspect(): Promise<ReadAccountConfirmationView> {
    const observed = await this.confirmation.inspect();
    this.observed ??= structuredClone(observed);
    return observed;
  }

  async confirm(confirmationId: string): Promise<ReadAccountConfirmationView> {
    if (!this.observed || confirmationId !== this.observed.confirmationId)
      throw new BridgeError("refused", "CHATGPT_ACCOUNT_CONFIRMATION_INVALID");
    await this.confirmation.confirm(confirmationId);
    this.approved = true;
    return this.projection()!;
  }
}
