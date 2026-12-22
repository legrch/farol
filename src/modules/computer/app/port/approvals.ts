import type { ComputerApproval } from "../../domain/authority";

export interface ComputerApprovalRepository {
  get(computerId: string): Promise<ComputerApproval | null>;
}
