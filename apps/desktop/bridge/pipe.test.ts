import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { expect, it, vi } from "vitest";
import { Pipe } from "./pipe.ts";

function setup() {
  const child = Object.assign(new EventEmitter(), {
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
  });
  const heard = {
    data: vi.fn(),
    end: vi.fn(),
    streamError: vi.fn(),
    diagnostic: vi.fn(),
    childError: vi.fn(),
    childClose: vi.fn(),
  };
  const pipe = new Pipe(child as unknown as ChildProcessWithoutNullStreams);
  pipe.attach(heard);
  return { child, heard, pipe };
}

it("hears each stream and the child itself", () => {
  const { child, heard } = setup();
  child.stdout.emit("data", Buffer.from("frame"));
  child.stderr.emit("data", Buffer.from("line"));
  child.stdout.emit("error", new Error("read"));
  child.stdin.emit("error", new Error("write"));
  child.stderr.emit("error", new Error("diagnostic"));
  child.stdout.emit("end");
  child.emit("error", new Error("spawn"));
  child.emit("close", 0, null);
  expect(heard.data).toHaveBeenCalledExactlyOnceWith(Buffer.from("frame"));
  expect(heard.diagnostic).toHaveBeenCalledExactlyOnceWith(Buffer.from("line"));
  expect(heard.streamError).toHaveBeenCalledTimes(3);
  expect(heard.end).toHaveBeenCalledTimes(1);
  expect(heard.childError).toHaveBeenCalledTimes(1);
  expect(heard.childClose).toHaveBeenCalledExactlyOnceWith(0, null);
});

it("is full from a write that was not taken whole until it drains", () => {
  const { child, pipe } = setup();
  const write = vi.spyOn(child.stdin, "write").mockReturnValue(true);
  pipe.write(Buffer.from("a"));
  expect(pipe.full).toBe(false);
  write.mockReturnValue(false);
  pipe.write(Buffer.from("b"));
  expect(pipe.full).toBe(true);
  child.stdin.emit("drain");
  expect(pipe.full).toBe(false);
});

it("leaves nothing on a child it lets go of", () => {
  const { child, pipe } = setup();
  const sources = [child, child.stdin, child.stdout, child.stderr];
  const count = () =>
    sources.map((source) =>
      ["data", "end", "error", "close", "drain"].map((event) =>
        source.listenerCount(event),
      ),
    );
  const attached = count();
  pipe.detach();
  const bare = count();
  expect(bare).not.toEqual(attached);
  pipe.attach({
    data: () => {},
    end: () => {},
    streamError: () => {},
    diagnostic: () => {},
    childError: () => {},
    childClose: () => {},
  });
  vi.spyOn(child.stdin, "write").mockReturnValue(false);
  pipe.write(Buffer.from("a"));
  pipe.write(Buffer.from("the question"));
  pipe.detach();
  expect(count()).toEqual(bare);
  expect(child.listenerCount("close")).toBe(0);
});
