import { describe, expect, it } from "vitest";
import { AnsiLog } from "./ansi";

const text = (log: AnsiLog) => log.lines.map((l) => l.map((s) => s.text).join(""));

describe("AnsiLog", () => {
  it("styles SGR colours and resets them", () => {
    const log = new AnsiLog();
    log.push("\x1b[1;32mok\x1b[0m done\n");
    expect(log.lines[0]).toEqual([
      { text: "ok", style: "dash-ansi-32 dash-ansi-bold" },
      { text: " done", style: "" },
    ]);
    expect(text(log)).toEqual(["ok done", ""]);
  });

  it("keeps an escape sequence split across pieces", () => {
    const log = new AnsiLog();
    log.push("a\x1b[3");
    log.push("1mb\x1b[39mc");
    expect(log.lines[0]).toEqual([
      { text: "a", style: "" },
      { text: "b", style: "dash-ansi-31" },
      { text: "c", style: "" },
    ]);
  });

  it("drops other control sequences and skips 256-colour arguments", () => {
    const log = new AnsiLog();
    log.push("\x1b[2K\x1b]0;title\x07x\x1b[38;5;196my\x1b[1mz\x1b[0m");
    expect(log.lines[0]).toEqual([
      { text: "xy", style: "" },
      { text: "z", style: "dash-ansi-bold" },
    ]);
  });

  it("restarts a line on a lone carriage return, also across pieces", () => {
    const log = new AnsiLog();
    log.push("10%\r50%\r");
    log.push("100%\r\ndone\r");
    log.push("\nnext");
    expect(text(log)).toEqual(["100%", "done", "next"]);
  });

  it("keeps finished lines identical, so they are not drawn again", () => {
    const log = new AnsiLog();
    log.push("one\ntw");
    const first = log.lines[0];
    log.push("o\n");
    expect(log.lines[0]).toBe(first);
    expect(text(log)).toEqual(["one", "two", ""]);
  });
});
