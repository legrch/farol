import type { WebContents } from "electron";
import { trackRouteReadiness } from "./ready";
import { gateRoutePage } from "./gate";
import type { LiveRoute } from "../surface/live";
import { protectsManualMessages } from "../options";
import type { SignIn } from "../surface/signin";
import type { ChatGptRouteSurface } from "../surface/surface";

export type DocumentPorts = Readonly<{
  live: LiveRoute;
  opening: () => boolean;
  wantsReveal: () => boolean;
  title: () => string;
  signInMode: () => boolean;
  signIn: () => Pick<SignIn, "blocked" | "requestReturn">;
  reportConversation: (contents: WebContents) => void;
  activity: Readonly<{
    start: (contents: WebContents) => void;
    running: () => boolean | null;
    stop: () => void;
  }>;
}>;

/**
 * The document in the route's window: whether it is loaded, lost or on its way,
 * and which one it is. Every other part of the route reads it live.
 */
export class RouteDocument {
  private load: "failed" | "loaded" = "failed";
  private routeDocumentLoadFailed = false;
  // Why the current page shows nothing the owner can use. It ends when another
  // document commits, or a new surface is made.
  private lost: "no" | "failed" | "crashed" | "unresponsive" = "no";
  // A document has committed on the current surface.
  private committed = false;
  private routeDocumentAwaitingCommit = false;
  private routeDocumentGeneration = 0;
  // A same-document provider CID adoption is not document replacement. The
  // counter above retains its semantics; this physical epoch tracks documents.
  private chatPhysicalDocumentGeneration = 0;

  constructor(private readonly ports: DocumentPorts) {}

  loaded = (): boolean => this.load === "loaded";
  loadFailed = (): boolean => this.routeDocumentLoadFailed;
  awaitingCommit = (): boolean => this.routeDocumentAwaitingCommit;
  generation = (): number => this.routeDocumentGeneration;
  physicalGeneration = (): number => this.chatPhysicalDocumentGeneration;

  /** A new surface: nothing has loaded in it, and nothing went wrong yet. */
  begin(): void {
    this.routeDocumentLoadFailed = false;
    this.routeDocumentAwaitingCommit = false;
    this.lost = "no";
    this.committed = false;
  }

  opened(): void {
    this.load = "loaded";
  }

  openFailed(candidate: ChatGptRouteSurface): void {
    this.load = "failed";
    if (!this.committed && this.ports.live.surface() === candidate)
      this.lost = "failed";
    this.publish("failed");
  }

  /** The window is gone. */
  release(): void {
    this.load = "failed";
  }

  /** The page shows nothing the owner can use: its load failed, it crashed or
   * it does not respond. The shell leaves it off the words that say so. */
  pageLost(): boolean {
    const surface = this.ports.live.surface();
    return surface !== null && !surface.isDestroyed() && this.lost !== "no";
  }

  /** The owner may replace it: it failed to load, or it is lost. */
  replaceable(): boolean {
    return this.load === "failed" || this.lost !== "no";
  }

  /** Current presentation state, also available if a renderer missed the load event. */
  loadState(): "loading" | "loaded" | "failed" {
    if (this.lost !== "no") return "failed";
    return this.ports.opening() && this.load !== "loaded"
      ? "loading"
      : this.load;
  }

  // The one way a load state leaves the route: a lost page is never "loaded".
  publish(state: "loading" | "loaded" | "failed"): void {
    this.ports.live.options.onLoadStateChanged?.(
      this.lost === "no" ? state : "failed",
    );
  }

  setUnresponsive(surface: ChatGptRouteSurface, value: boolean): void {
    if (this.ports.live.surface() !== surface) return;
    if (value && this.lost === "no") this.lost = "unresponsive";
    else if (!value && this.lost === "unresponsive") this.lost = "no";
    else return;
    this.publish(this.load);
  }

  /** Takes away a protected page whose gate could not be installed. */
  blockUnsafe(contents: WebContents): void {
    const { live, activity } = this.ports;
    if (!live.owns(contents)) return;
    this.load = "failed";
    this.publish("failed");
    activity.stop();
    const candidate = live.surface();
    if (candidate && !candidate.isDestroyed()) candidate.destroy();
  }

  /** Follows the navigations of the route's own page. */
  follow(contents: WebContents, allowed: (url: string) => boolean): void {
    const { live, activity, signIn, ...ports } = this.ports;
    const { options } = live;
    trackRouteReadiness(contents, {
      allowed,
      owns: () => live.owns(contents),
      state: {
        load: () => this.load,
        setLoad: (load) => {
          this.load = load;
        },
        loadFailed: this.loadFailed,
        setLoadFailed: (failed) => {
          this.routeDocumentLoadFailed = failed;
          if (failed) this.lost = "failed";
        },
        awaitingCommit: this.awaitingCommit,
        setAwaitingCommit: (awaiting) => {
          this.routeDocumentAwaitingCommit = awaiting;
        },
        advanceDocument: () => {
          this.routeDocumentGeneration += 1;
        },
        advancePhysicalDocument: () => {
          this.chatPhysicalDocumentGeneration += 1;
        },
      },
      surface: {
        hide: () => live.surface()?.hide(),
        reveal: () => {
          if (ports.wantsReveal()) live.surface()?.reveal();
        },
        isWindow: () => live.surface()?.kind === "window",
      },
      options: {
        requireApp: () => protectsManualMessages(options),
        collapseSidebar: () => Boolean(options.collapseSidebarByDefault),
        homeUrl: () => options.homeUrl,
        signInMode: ports.signInMode,
        title: ports.title,
        observesTaskActivity: () => Boolean(options.onTaskActivityChanged),
      },
      events: {
        loadState: (state) => this.publish(state),
        committed: () => {
          this.committed = true;
          this.lost = "no";
          options.onDocumentCommitted?.();
        },
        crashed: () => {
          this.lost = "crashed";
        },
        conversationUrl: () => ports.reportConversation(contents),
        blocked: (diagnostic) => signIn().blocked(diagnostic),
        signInReturn: () => signIn().requestReturn(),
        taskOutcomeUnknown: () =>
          options.onTaskActivityChanged?.("outcome_unknown"),
      },
      gate: {
        install: () => gateRoutePage(live, contents),
        blockUnsafe: () => this.blockUnsafe(contents),
      },
      activity: {
        start: () => activity.start(contents),
        running: activity.running,
        stop: activity.stop,
      },
    });
  }
}
