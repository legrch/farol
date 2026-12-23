import { BridgeError, type Client } from "./client.ts";

/**
 * The updater's way into one core, which the core ends before it closes its
 * pipe. A request still out then would be left unknown, and a poll Go can no
 * longer answer fails the core's own exit.
 */
export class UpdateChannel implements Pick<Client, "request"> {
  private readonly out = new Set<Promise<unknown>>();
  private ended = false;

  constructor(private readonly client: Pick<Client, "request">) {}

  request(
    ...call: Parameters<Client["request"]>
  ): ReturnType<Client["request"]> {
    if (this.ended)
      return Promise.reject(
        new BridgeError("unavailable", "backend_unavailable"),
      );
    const sent = this.client.request(...call);
    const answered = () => void this.out.delete(sent);
    this.out.add(sent);
    void sent.then(answered, answered);
    return sent;
  }

  /** Takes no more requests and waits for every one that is out. */
  async end(): Promise<void> {
    this.ended = true;
    await Promise.allSettled([...this.out]);
  }
}
