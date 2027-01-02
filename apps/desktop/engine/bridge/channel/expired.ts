// The calls that expired alone and whose answer may still come. A late answer is
// matched here against what was asked and dropped, or handed to the receiver its
// caller named; it is never taken for the answer of another call.
import type { Pending } from "../call.ts";
import { mismatchOf } from "./correlation.ts";
import type { ResponseCorrelation } from "../process/lifecycle.ts";
import {
  matchesDiagnostic,
  type DiagnosticObservation,
} from "../observation.ts";
import type { Context, Outcome, Response } from "../wire.ts";

export class ExpiredCalls {
  // Never evict unresolved diagnostic IDs: a late original reply must retain
  // its correlation. At capacity only new diagnostics backpressure; ordinary
  // requests stay independent.
  private readonly diagnostics = new Map<string, DiagnosticObservation>();
  // Calls that expired alone and are still awaited, so that a late answer is
  // known for what it is. At capacity only new ones backpressure.
  private readonly calls = new Map<
    string,
    Readonly<{
      method: string;
      callerId: string;
      operationId?: string | undefined;
      late?: ((outcome: Outcome) => void) | undefined;
    }>
  >();

  keep(wireId: string, pending: Pending): void {
    this.calls.set(wireId, {
      method: pending.method,
      callerId: pending.callerId,
      operationId: pending.operationId,
      late: pending.late,
    });
  }

  keepDiagnostic(wireId: string, original: DiagnosticObservation): void {
    this.diagnostics.set(wireId, original);
  }

  awaited(method: string): number {
    return [...this.calls.values()].filter((item) => item.method === method)
      .length;
  }

  get diagnosticCount(): number {
    return this.diagnostics.size;
  }

  /**
   * Whether the answer names an expired call. One that is not what that call
   * asked for is told as crossed instead of taken.
   */
  take(
    response: Response,
    context: Context | undefined,
    crossed: (correlation: ResponseCorrelation) => void,
  ): boolean {
    if (!response.id) return false;
    const call = this.calls.get(response.id);
    if (call) {
      const { result } = response;
      const mismatch = result
        ? mismatchOf(result, response.id, context, call.operationId)
        : "fault";
      if (!result || mismatch) {
        crossed({ lane: "expired-call", mismatch: mismatch ?? "fault" });
        return true;
      }
      this.calls.delete(response.id);
      try {
        call.late?.({ ...result, requestId: call.callerId });
      } catch {
        // The receiver cannot invalidate the pipe.
      }
      return true;
    }
    const diagnostic = this.diagnostics.get(response.id);
    if (!diagnostic) return false;
    const { result } = response;
    const mismatch = result
      ? mismatchOf(result, response.id, context)
      : "fault";
    if (!result || mismatch || !matchesDiagnostic(result, diagnostic))
      crossed({
        lane:
          diagnostic.kind === "health" ? "expired-health" : "expired-polling",
        mismatch: mismatch ?? "diagnostic",
      });
    else this.diagnostics.delete(response.id);
    return true;
  }

  clear(): void {
    this.diagnostics.clear();
    this.calls.clear();
  }
}
