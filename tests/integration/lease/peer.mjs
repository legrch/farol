// The TypeScript side of lease_test.go: the real promotion lease, driven by one
// command per line on stdin with one answer per line on stdout. Node strips the
// types of lease.ts itself.
import { createInterface } from "node:readline";
import {
  acquirePromotionLease,
  isPromotionLeaseHeldSync,
  releasePromotionLease,
  verifyPromotionLease,
} from "../../../apps/desktop/host/startup/lease.ts";

const [userData, generation] = process.argv.slice(2);
let held = null;

const commands = {
  async acquire(role) {
    held = await acquirePromotionLease(userData, generation, role);
    return held ? "held" : "busy";
  },
  async release() {
    await releasePromotionLease(held);
    return "released";
  },
  verify: async () => String(await verifyPromotionLease(held)),
  probe: async () => String(isPromotionLeaseHeldSync(userData)),
};

for await (const line of createInterface({ input: process.stdin })) {
  const [command, argument] = line.split(" ");
  process.stdout.write(`${await commands[command](argument)}\n`);
}
