import type { BrowserDriver } from "../../engine/bridge/chat/browser.ts";
import type {
  BrowserPrepare,
  BrowserPrepared,
  BrowserVerifySend,
  BrowserVerified,
  BrowserSend,
  BrowserSent,
  BrowserObserve,
  BrowserObserved,
} from "../../engine/bridge/wire.ts";
import { BrowserLeases } from "./chat/lease.ts";
import { BrowserSender } from "./chat/send.ts";
import { observe } from "./chat/observe.ts";
import type { GoChatBrowserDependencies } from "./chat/session.ts";

export type {
  AssignedChatBrowser,
  GoChatBrowserDependencies,
} from "./chat/session.ts";
export type { QualifiedControlTranslation } from "./control.ts";

/** Mechanical physical adapter only. The host assigns routes. Go owns
 * allocation, intent, journals, results and ACK. The driver retains bounded
 * transient observation pages and witnesses for correlation.
 */
export class GoChatBrowserDriver implements BrowserDriver {
  private readonly leases: BrowserLeases;
  private readonly sender: BrowserSender;

  constructor(deps: GoChatBrowserDependencies) {
    this.leases = new BrowserLeases(deps);
    this.sender = new BrowserSender(this.leases);
  }

  prepare(input: BrowserPrepare): Promise<BrowserPrepared> {
    return this.leases.prepare(input);
  }

  verifySend(input: BrowserVerifySend): Promise<BrowserVerified> {
    return this.sender.verifySend(input);
  }

  send(input: BrowserSend): Promise<BrowserSent> {
    return this.sender.send(input);
  }

  observe(input: BrowserObserve): Promise<BrowserObserved> {
    return observe(this.leases, input);
  }
}
