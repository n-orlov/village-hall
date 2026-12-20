import { describe, expect, it } from "vitest";
import {
  BatchRunner,
  oneLine,
  summarize,
  type BatchItem,
  type Outcome,
} from "./batch";
import { Selection } from "./selection";

const refs = ["board-1", "board-2", "board-3", "board-4"];
const items = (list = refs): BatchItem[] =>
  list.map((r) => ({ key: r, ref: r }));
const ok = (ref: string): Outcome => ({ key: ref, ref, status: "ok" });
const failed = (ref: string, message: string): Outcome => ({
  key: ref,
  ref,
  status: "failed",
  message,
});
const skipped = (ref: string, reason: string): Outcome => ({
  key: ref,
  ref,
  status: "skipped",
  reason,
});

function selected(keys: string[] = refs, ticked: string[] = keys): Selection {
  const s = new Selection();
  s.setVisible(keys);
  for (const k of ticked) s.toggle(k);
  return s;
}

describe("batch runner", () => {
  it("runs the steps in the order given, one at a time", async () => {
    const seen: string[] = [];
    let inFlight = 0;
    let most = 0;
    const result = await new BatchRunner().run(
      items(["board-3", "board-1", "board-2"]),
      async (item) => {
        inFlight++;
        most = Math.max(most, inFlight);
        await Promise.resolve();
        seen.push(item.ref);
        inFlight--;
      },
      { selection: selected(), verb: "Closed" },
    );
    expect(seen).toEqual(["board-3", "board-1", "board-2"]);
    expect(most).toBe(1);
    expect(result?.outcomes.map((o) => o.key)).toEqual([
      "board-3",
      "board-1",
      "board-2",
    ]);
  });

  it("continues after a failure and never retries a step", async () => {
    const calls: string[] = [];
    const result = await new BatchRunner().run(
      items(),
      async (item) => {
        calls.push(item.ref);
        if (item.ref === "board-2") throw new Error("already closed");
      },
      { selection: selected(), verb: "Closed" },
    );
    expect(calls).toEqual(refs);
    expect(result?.outcomes).toEqual([
      ok("board-1"),
      failed("board-2", "already closed"),
      ok("board-3"),
      ok("board-4"),
    ]);
  });

  it("reports a thrown non-error by its text", async () => {
    const result = await new BatchRunner().run(
      items(["board-1"]),
      () => Promise.reject("no route"),
      { selection: selected(["board-1"]), verb: "Closed" },
    );
    expect(result?.outcomes).toEqual([failed("board-1", "no route")]);
  });

  it("reports skipped outcomes without running the step", async () => {
    const calls: string[] = [];
    const list: BatchItem[] = [
      { key: "board-1", ref: "board-1" },
      { key: "board-2", ref: "board-2", skip: "has a live lease" },
      { key: "board-3", ref: "board-3" },
    ];
    const result = await new BatchRunner().run(
      list,
      async (item) => {
        calls.push(item.ref);
        if (item.ref === "board-3") return { skipped: "not done" };
      },
      {
        selection: selected(["board-1", "board-2", "board-3"]),
        verb: "Reopened",
      },
    );
    expect(calls).toEqual(["board-1", "board-3"]);
    expect(result?.outcomes).toEqual([
      ok("board-1"),
      skipped("board-2", "has a live lease"),
      skipped("board-3", "not done"),
    ]);
    expect(result?.summary).toBe("Reopened 1, 2 skipped");
  });

  it("refuses a second run while one is in flight", async () => {
    const runner = new BatchRunner();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => (release = r));
    const calls: string[] = [];
    const first = runner.run(
      items(["board-1"]),
      async (item) => {
        calls.push(item.ref);
        await gate;
      },
      { selection: selected(["board-1"]), verb: "Closed" },
    );
    expect(runner.running).toBe(true);
    const second = await runner.run(
      items(["board-2"]),
      async (item) => void calls.push(item.ref),
      {
        selection: selected(["board-2"]),
        verb: "Closed",
      },
    );
    expect(second).toBeUndefined();
    release();
    expect((await first)?.summary).toBe("Closed 1");
    expect(calls).toEqual(["board-1"]);
    expect(runner.running).toBe(false);
    const third = await runner.run(items(["board-2"]), async () => undefined, {
      selection: selected(["board-2"]),
      verb: "Closed",
    });
    expect(third?.summary).toBe("Closed 1");
  });

  it("shows the progress while it runs and none when idle", async () => {
    const runner = new BatchRunner();
    expect(runner.progress("Closing")).toBe("");
    const seen: string[] = [];
    runner.subscribe((r) => seen.push(r.progress("Closing")));
    await runner.run(items(["board-1", "board-2"]), async () => undefined, {
      selection: selected(["board-1", "board-2"]),
      verb: "Closed",
    });
    expect(seen).toContain("Closing 1 of 2");
    expect(seen).toContain("Closing 2 of 2");
    expect(seen[seen.length - 1]).toBe("");
    expect(runner.current).toBe(0);
    expect(runner.total).toBe(0);
  });

  it("runs only the selection of the run in flight, and none when idle", async () => {
    const runner = new BatchRunner();
    const mine = selected(["board-1"]);
    const other = selected(["board-2"]);
    expect(runner.runs(mine)).toBe(false);
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => (release = r));
    const first = runner.run(items(["board-1"]), async () => gate, {
      selection: mine,
      verb: "Acknowledged",
    });
    expect(runner.runs(mine)).toBe(true);
    expect(runner.runs(other)).toBe(false);
    const refused = await runner.run(items(["board-2"]), async () => undefined, {
      selection: other,
      verb: "Closed",
    });
    expect(refused).toBeUndefined();
    expect(runner.runs(mine)).toBe(true);
    expect(runner.runs(other)).toBe(false);
    release();
    await first;
    expect(runner.runs(mine)).toBe(false);
    const second = runner.run(items(["board-2"]), async () => undefined, {
      selection: other,
      verb: "Closed",
    });
    expect(runner.runs(other)).toBe(true);
    expect(runner.runs(mine)).toBe(false);
    await second;
    expect(runner.runs(other)).toBe(false);
  });

  it("runs no selection once a run is cancelled", async () => {
    const runner = new BatchRunner();
    const mine = selected(["board-1"]);
    await runner.run(items(["board-1"]), async () => undefined, {
      selection: mine,
      verb: "Closed",
      confirm: () => false,
    });
    expect(runner.runs(mine)).toBe(false);
  });

  it("frees the runner when a run is cancelled or throws out of the confirm", async () => {
    const runner = new BatchRunner();
    await expect(
      runner.run(items(), async () => undefined, {
        selection: selected(),
        verb: "Closed",
        confirm: () => Promise.reject(new Error("boom")),
      }),
    ).rejects.toThrow("boom");
    expect(runner.running).toBe(false);
  });
});

describe("batch summary", () => {
  it("reads Closed 11 when nothing failed", () => {
    const all = Array.from({ length: 11 }, (_, i) => ok(`board-${i + 1}`));
    expect(summarize("Closed", all)).toBe("Closed 11");
  });

  it("names the one failure", () => {
    const list = [
      ...Array.from({ length: 11 }, (_, i) => ok(`board-${i + 1}`)),
      failed("board-12", "already closed"),
    ];
    expect(summarize("Closed", list)).toBe(
      "Closed 11, 1 failed: board-12 already closed",
    );
  });

  it("names the first of three failures and counts the others", () => {
    const list = [
      ok("board-1"),
      failed("board-2", "conflict"),
      failed("board-3", "not found"),
      failed("board-4", "denied"),
    ];
    expect(summarize("Closed", list)).toBe(
      "Closed 1, 3 failed: board-2 conflict, and 2 more",
    );
  });

  it("says only the skipped count when nothing failed", () => {
    expect(
      summarize("Marked done", [
        ok("board-1"),
        skipped("board-2", "leased"),
        skipped("board-3", "leased"),
      ]),
    ).toBe("Marked done 1, 2 skipped");
    expect(summarize("Closed", [skipped("board-2", "leased")])).toBe(
      "Closed 0, 1 skipped",
    );
  });

  it("puts failures before skipped in a mixed run", () => {
    const list = [
      ok("board-1"),
      failed("board-2", "conflict"),
      failed("board-3", "denied"),
      skipped("board-4", "leased"),
    ];
    expect(summarize("Closed", list)).toBe(
      "Closed 1, 2 failed: board-2 conflict, and 1 more, 1 skipped",
    );
  });
});

describe("batch summary on one line", () => {
  const multi = "server said:\n  no such task\r\n\tgone";
  it("folds a multi-line first failure into one line and keeps the full reason on the outcome and selection", async () => {
    const selection = selected(["board-1", "board-2"]);
    const result = await new BatchRunner().run(
      items(["board-1", "board-2"]),
      async (item) => {
        if (item.ref === "board-1") throw new Error(multi);
      },
      { selection, verb: "Closed" },
    );
    expect(result?.summary).toBe(
      "Closed 1, 1 failed: board-1 server said:   no such task gone",
    );
    expect(result?.summary).not.toMatch(/[\r\n]/);
    expect(result?.outcomes[0]).toEqual({
      key: "board-1",
      ref: "board-1",
      status: "failed",
      message: multi,
    });
    expect(selection.reason("board-1")).toBe(multi);
  });

  it("keeps the count, additional-failure and skipped parts on the same single line", () => {
    const list = [
      ok("board-1"),
      failed("board-2", "a\nb"),
      failed("board-3", "c\nd"),
      skipped("board-4", "leased\nby x"),
    ];
    expect(summarize("Closed", list)).toBe(
      "Closed 1, 2 failed: board-2 a b, and 1 more, 1 skipped",
    );
  });

  it("folds other line separators, a trailing break and a multi-line ref", () => {
    expect(
      summarize("Closed", [failed("board-2", "x\u2028y\u2029z\u0085w\n")]),
    ).toBe("Closed 0, 1 failed: board-2 x y z w ");
    expect(summarize("Closed", [failed("a\nb", "bad")])).toBe(
      "Closed 0, 1 failed: a b bad",
    );
    expect(oneLine("  a \n\n b  ")).toBe("  a   b  ");
  });

  it("turns a run of line boundaries or controls at either end into one space, never dropping it", () => {
    expect(oneLine("\n\r\na\u2028")).toBe(" a ");
    expect(oneLine("\tindented")).toBe(" indented");
    expect(oneLine("\u0000\u007f\u009f")).toBe(" ");
    expect(oneLine("\n")).toBe(" ");
    expect(oneLine("")).toBe("");
    expect(summarize("Closed", [failed("board-2", "\r\ngone\t")])).toBe(
      "Closed 0, 1 failed: board-2  gone ",
    );
  });

  it("folds a tab, NUL, DEL and the C1 controls like a line break", () => {
    expect(oneLine("a\tb")).toBe("a b");
    expect(oneLine("a\t\tb")).toBe("a b");
    expect(oneLine("nul\u0000del\u007fcsi\u009bend")).toBe("nul del csi end");
    expect(oneLine("x\u0001\u0008\u001b\u001fy")).toBe("x y");
    expect(oneLine("x\u0080\u0085\u009fy")).toBe("x y");
    expect(oneLine("a\t\n\u0000 b")).toBe("a  b");
    for (let code = 0; code <= 0x9f; code++) {
      if (code > 0x1f && code < 0x7f) continue;
      const c = String.fromCharCode(code);
      expect(oneLine(`a${c}b`)).toBe("a b");
    }
  });

  // Every boundary a line splitter honours (Python str.splitlines, the strictest common reader): LF, CR, VT, FF, the C0
  // file/group/record separators, NEL, U+2028 and U+2029.
  const breaks = [
    "\n",
    "\r",
    "\v",
    "\f",
    "\u001c",
    "\u001d",
    "\u001e",
    "\u0085",
    "\u2028",
    "\u2029",
  ];
  const lines = (text: string): string[] =>
    breaks.reduce(
      (parts, b) => parts.flatMap((p) => p.split(b)),
      [text.replaceAll("\r\n", "\n")],
    );

  it("folds a record separator in the first failure and keeps it on the outcome and the selection", async () => {
    const message = "cannot reopen\u001ealready open";
    const selection = selected(["board-1"]);
    const result = await new BatchRunner().run(
      items(["board-1"]),
      async () => {
        throw new Error(message);
      },
      { selection, verb: "Reopened" },
    );
    expect(result?.summary).toBe(
      "Reopened 0, 1 failed: board-1 cannot reopen already open",
    );
    expect(lines(result?.summary ?? "")).toHaveLength(1);
    expect(result?.outcomes[0]).toEqual({
      key: "board-1",
      ref: "board-1",
      status: "failed",
      message,
    });
    expect(selection.reason("board-1")).toBe(message);
  });

  it("folds a line break in the verb", () => {
    const summary = summarize("Marked\ndone", [
      ok("board-1"),
      failed("board-2", "leased"),
    ]);
    expect(summary).toBe("Marked done 1, 1 failed: board-2 leased");
    expect(lines(summary)).toHaveLength(1);
  });

  it("folds every other line boundary in the message, the ref and the verb", () => {
    expect(
      summarize("Closed", [
        failed("board-2", "a\u000bb\u000cc\u001cd\u001de\u001ef"),
      ]),
    ).toBe("Closed 0, 1 failed: board-2 a b c d e f");
    expect(
      summarize("Tagged\u2028", [
        failed("bo\u2029ard-9", "x\r\ny"),
        skipped("board-3", "r\u001es"),
      ]),
    ).toBe("Tagged  0, 1 failed: bo ard-9 x y, 1 skipped");
    for (const c of breaks) {
      const summary = summarize(`Closed${c}`, [
        failed(`board${c}2`, `one${c}two`),
        failed("board-3", "z"),
      ]);
      expect(summary).toBe("Closed  0, 2 failed: board 2 one two, and 1 more");
      expect(lines(summary)).toHaveLength(1);
    }
  });

  it("keeps a first failure that already fits on one line exactly as it is", () => {
    const messages = [
      'expected "in  progress"',
      "a  b",
      "  padded  ",
      " ",
      "nbsp\u00a0and\u00a0\u00a0run",
      "en\u2002em\u2003thin\u2009ideographic\u3000space",
      "\u00a0leading and trailing nbsp\u00a0",
      "conflict   (board-2)  —  409",
    ];
    for (const message of messages) {
      expect(summarize("Closed", [failed("board-2", message)])).toBe(
        `Closed 0, 1 failed: board-2 ${message}`,
      );
      expect(oneLine(message)).toBe(message);
    }
    expect(
      summarize("Closed", [failed("board-7", 'expected "in  progress"')]),
    ).toBe('Closed 0, 1 failed: board-7 expected "in  progress"');
  });

  it("folds only the line boundaries and controls of a message that also has spaces and NBSP", () => {
    expect(
      summarize("Closed", [failed("board-2", "a  b\n\tc \r\n d\t")]),
    ).toBe("Closed 0, 1 failed: board-2 a  b c   d ");
    expect(
      summarize("Closed", [failed("board-2", "a\u00a0\u00a0b\n  c")]),
    ).toBe("Closed 0, 1 failed: board-2 a\u00a0\u00a0b   c");
  });

  it("passes a single-line message through the runner unchanged and keeps it on the outcome and selection", async () => {
    const message = "refused:  lease\u00a0held  by x";
    const selection = selected(["board-1"]);
    const result = await new BatchRunner().run(
      items(["board-1"]),
      async () => {
        throw new Error(message);
      },
      { selection, verb: "Closed" },
    );
    expect(result?.summary).toBe(`Closed 0, 1 failed: board-1 ${message}`);
    expect(selection.reason("board-1")).toBe(message);
  });

  it("keeps ordinary text unchanged", () => {
    expect(oneLine("already closed (board-2) — 409")).toBe(
      "already closed (board-2) — 409",
    );
  });
});

describe("batch outcomes on the selection", () => {
  it("unticks ok items", async () => {
    const selection = selected();
    await new BatchRunner().run(items(), async () => undefined, {
      selection,
      verb: "Closed",
    });
    expect(selection.keys).toEqual([]);
    expect(selection.count).toBe(0);
  });

  it("ticks failed and skipped items with their text and unticks the ok ones", async () => {
    const selection = selected();
    const list = items().map((i) =>
      i.ref === "board-3" ? { ...i, skip: "has a live lease" } : i,
    );
    await new BatchRunner().run(
      list,
      async (item) => {
        if (item.ref === "board-2") throw new Error("already closed");
      },
      { selection, verb: "Closed" },
    );
    expect(selection.keys).toEqual(["board-2", "board-3"]);
    expect(selection.reason("board-2")).toBe("already closed");
    expect(selection.reason("board-3")).toBe("has a live lease");
    expect(selection.reason("board-1")).toBeUndefined();
  });

  it("ticks a failed item of a Close all run that was sent unticked", async () => {
    const selection = selected(refs, ["board-1"]);
    await new BatchRunner().run(
      items(),
      async (item) => {
        if (item.ref === "board-4") throw new Error("conflict");
      },
      { selection, verb: "Closed" },
    );
    expect(selection.keys).toEqual(["board-4"]);
    expect(selection.reason("board-4")).toBe("conflict");
  });

  it("does not tick a failed item that left the visible keys, and still counts it", async () => {
    const selection = selected();
    const result = await new BatchRunner().run(
      items(),
      async (item) => {
        if (item.ref === "board-1") {
          selection.setVisible(["board-2", "board-3", "board-4"]);
          throw new Error("already closed");
        }
      },
      { selection, verb: "Closed" },
    );
    expect(selection.keys).toEqual([]);
    expect(selection.has("board-1")).toBe(false);
    expect(selection.reason("board-1")).toBeUndefined();
    expect(result?.summary).toBe("Closed 3, 1 failed: board-1 already closed");
  });

  it("never re-ticks a failed item that left before its outcome landed, even if a stale read brings it back", async () => {
    const selection = selected();
    const result = await new BatchRunner().run(
      items(),
      async (item) => {
        if (item.ref === "board-1") {
          selection.setVisible(["board-2", "board-3", "board-4"]);
          selection.setStale(true); // a read is now pending
          throw new Error("already closed");
        }
      },
      { selection, verb: "Closed" },
    );
    selection.setVisible(refs); // the stale read brings board-1 back
    selection.setStale(false);
    expect(selection.keys).toEqual([]);
    expect(selection.reason("board-1")).toBeUndefined();
    expect(result?.summary).toBe("Closed 3, 1 failed: board-1 already closed");
  });

  it("never re-ticks a skipped item that left before its outcome landed, even if a stale read brings it back", async () => {
    const selection = selected();
    selection.setVisible(["board-2", "board-3", "board-4"]);
    selection.setStale(true);
    const list = items().map((i) =>
      i.ref === "board-1" ? { ...i, skip: "has a live lease" } : i,
    );
    const result = await new BatchRunner().run(list, async () => undefined, {
      selection,
      verb: "Marked done",
    });
    selection.setVisible(refs);
    selection.setStale(false);
    expect(selection.keys).toEqual([]);
    expect(selection.has("board-1")).toBe(false);
    expect(result?.summary).toBe("Marked done 3, 1 skipped");
  });

  it("ticks a deferred failure only when the key is still visible after the hold lifts", async () => {
    const selection = selected();
    selection.setStale(true);
    await new BatchRunner().run(
      items(),
      async (item) => {
        if (item.ref === "board-2" || item.ref === "board-3")
          throw new Error("refused");
      },
      { selection, verb: "Closed" },
    );
    selection.setVisible(["board-1", "board-3", "board-4"]); // board-2 left with the read
    selection.setStale(false);
    expect(selection.keys).toEqual(["board-3"]);
    expect(selection.reason("board-3")).toBe("refused");
    expect(selection.reason("board-2")).toBeUndefined();
  });

  it("leaves the items and the selection as they were when the confirm is cancelled", async () => {
    const selection = selected(refs, ["board-1", "board-3"]);
    const calls: string[] = [];
    const runner = new BatchRunner();
    const result = await runner.run(
      items(),
      async (item) => void calls.push(item.ref),
      {
        selection,
        verb: "Closed",
        confirm: () => false,
      },
    );
    expect(result).toBeUndefined();
    expect(calls).toEqual([]);
    expect(selection.keys).toEqual(["board-1", "board-3"]);
    expect(runner.running).toBe(false);
  });

  it("runs once the confirm says yes", async () => {
    const selection = selected();
    const result = await new BatchRunner().run(items(), async () => undefined, {
      selection,
      verb: "Closed",
      confirm: async () => true,
    });
    expect(result?.summary).toBe("Closed 4");
  });
});
