export type ChatGptTaskObserver = Readonly<{
  // Await the dispatch permit before rechecking the page and owner.
  onDispatchIntent?: () => void | Promise<void>;
  // Synchronous owner fence after the final awaited page verification.
  beforeSend?: () => boolean;
  // A Ping: an empty composer is fenced to its own text, and the turn ends at
  // the click acknowledgement. This is not evidence that ChatGPT accepted the
  // message or answered it.
  ping?: boolean;
}>;
