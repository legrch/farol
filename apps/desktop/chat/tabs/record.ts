import { z } from "zod";

// What the desktop takes of the record in `live-tasks.json`, which the Go
// registry (`apps/engine/modules/chat/infra/repos/registry`) parses and writes:
// the address rule only.

// The conversation address a live task may hold, by the browser's URL parser.
// Go's rule is looser, so whatever sends an address to it asks this first.
export const conversationAddressSchema = z.url().max(2_048);
