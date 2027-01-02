// The question whether the engine still answers, asked after a call expired. One
// is out at a time, and every call that waits for its answer shares it.
import { BridgeError } from "../errors.ts";
import type { Outcome } from "../wire.ts";

export class AliveQuestion {
  private asking: Promise<boolean> | undefined;

  constructor(private readonly ask: () => Promise<Outcome>) {}

  // A call that expired met a slow engine or a silent one. One bounded question
  // at a time tells which: any answer keeps the client. None ends it, unless a
  // final call is still within its time. One that is still out was sent after any
  // final call that expires meanwhile, since that one has waited longer than a
  // question may. Says whether there was an answer.
  answered(): Promise<boolean> {
    const settled = (answered: boolean): boolean => {
      this.asking = undefined;
      return answered;
    };
    return (this.asking ??= this.ask().then(
      () => settled(true),
      (error: BridgeError) => settled(error.code !== "response_timeout"),
    ));
  }

  // An answer that leaves the effect before it open is the end. The question may
  // be one that was out already and ends sooner than the time of this effect:
  // then another one is asked, and that time, its own timer, is the end.
  async untilSettled(open: () => boolean, lost: () => void): Promise<void> {
    while (open()) if (await this.answered()) if (open()) lost();
  }
}
