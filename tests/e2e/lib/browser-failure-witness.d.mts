import type { BrowserPumpFailure } from "../../../apps/desktop/bridge/chat/browser.ts";
export function browserFailureCollector(): {
  failures: BrowserPumpFailure[];
  ingest(chunk: string | Buffer): void;
};
