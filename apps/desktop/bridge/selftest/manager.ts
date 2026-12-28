import type { Client } from "../client.ts";
import { BridgeError } from "../errors.ts";
import { CoreSelfTestMarker, readSelfTestMarkers } from "./marker.ts";
import { readSelfTestHistory } from "./records.ts";
import { openSelfTestOwner } from "./owner.ts";
import type { SelfTestSelection } from "./diagnostic.ts";
import type { ComputerAuthorityPublication, Context } from "../wire.ts";

// One owner per workspace and backend lifetime. Only read-only failed opens
// may be selected again; a started owner's unknown state remains in memory.
export class SelfTestManager {
  private readonly owners = new Map<
    string,
    ReturnType<typeof openSelfTestOwner>
  >();
  private readonly context: Readonly<Context>;
  private readonly unknown = new Map<string, SelfTestSelection>();
  private active = 0;
  private readonly opened = new Map<
    string,
    Awaited<ReturnType<typeof openSelfTestOwner>>
  >();
  constructor(
    private readonly client: Pick<Client, "request">,
    context: Context,
    private readonly checkLive: () => void,
    private readonly publication: () => ComputerAuthorityPublication,
  ) {
    this.context = Object.freeze({ ...context });
  }

  private async owner(workspaceId: string) {
    this.checkLive();
    let pending = this.owners.get(workspaceId);
    if (!pending) {
      pending = openSelfTestOwner(
        this.client,
        this.context,
        workspaceId,
        new CoreSelfTestMarker(this.client, this.context, workspaceId),
        this.checkLive,
      );
      this.owners.set(workspaceId, pending);
      // Only opening reads. Never discard an owner after a start has begun.
      pending.catch(() => {
        if (this.owners.get(workspaceId) === pending)
          this.owners.delete(workspaceId);
      });
    }
    const result = await pending;
    this.opened.set(workspaceId, result);
    this.checkLive();
    return result;
  }

  async history(workspaceId: string) {
    this.active++;
    try {
      await this.owner(workspaceId);
      const markers = await readSelfTestMarkers(
        this.client,
        this.context,
        workspaceId,
      );
      const records = await readSelfTestHistory(
        this.client,
        this.context,
        workspaceId,
      );
      this.checkLive();
      return Object.freeze({ markers, records });
    } finally {
      this.active--;
    }
  }

  async start(workspaceId: string) {
    this.active++;
    try {
      const owner = await this.owner(workspaceId);
      this.checkLive();
      const result = await owner.bridge.start(this.publication(), workspaceId);
      if (result.state === "unknown" || result.report?.status === "unknown")
        this.unknown.set(workspaceId, result.selection);
      return result;
    } finally {
      this.active--;
    }
  }

  async observe(workspaceId: string, selection: SelfTestSelection) {
    if (selection.workspaceId !== workspaceId)
      throw new BridgeError("refused", "invalid_self_test_observation");
    this.active++;
    try {
      const owner = await this.owner(workspaceId);
      this.checkLive();
      const result = await owner.bridge.observe(selection);
      if (
        result.state === "observed" &&
        result.report &&
        result.report.status !== "unknown" &&
        this.unknown.get(workspaceId)?.operationId === selection.operationId
      )
        this.unknown.delete(workspaceId);
      return result;
    } finally {
      this.active--;
    }
  }

  canRetire(): boolean {
    return (
      this.active === 0 &&
      this.unknown.size === 0 &&
      [...this.opened.values()].every(
        (owner) => !owner.bridge.unresolvedSelection,
      )
    );
  }

  pending(workspaceId: string): SelfTestSelection | undefined {
    return (
      this.unknown.get(workspaceId) ??
      this.opened.get(workspaceId)?.bridge.unresolvedSelection
    );
  }
}
