import type { RendererFacade } from "../../contract/facade";
import { submit } from "../submit";
import { fenced, type Outcome } from "../conversation/model";
import { accountIntention, boundPreview } from "./model";

/** Confirms once the account that was observed for the bound preview. */
export async function approve(
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> {
  const state = facade.getSnapshot();
  const exact = boundPreview(state);
  if (fenced(state) || !exact) return { kind: "skipped" };
  const account = exact.value.account;
  if (account?.state !== "observed") return { kind: "skipped" };
  const intention = accountIntention("approve", exact);
  if (state.intents[intention]) return { kind: "skipped" };
  sending();
  return submit(() =>
    facade.configure(
      {
        kind: "chatgpt.approve-readonly-account",
        operationId: exact.value.operationId,
        confirmationId: account.confirmationId,
      },
      intention,
    ),
  );
}
