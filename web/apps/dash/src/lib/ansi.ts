// AnsiLog turns a job's log, as it streams in, into lines of styled
// segments. Jobs print ANSI colour codes (SGR); other control sequences,
// such as cursor moves, are dropped. A carriage return without a newline
// starts the line again, as a terminal shows progress bars. Pieces may end
// inside an escape sequence; the rest waits for the next piece.

export interface Segment {
  text: string;
  // Space-separated class names, "" for plain text.
  style: string;
}

export type Line = readonly Segment[];

interface Style {
  fg: number; // 0 = default, 30–37 or 90–97
  bg: number; // 0 = default, 40–47 or 100–107
  bold: boolean;
  dim: boolean;
  italic: boolean;
  underline: boolean;
}

const plain: Style = { fg: 0, bg: 0, bold: false, dim: false, italic: false, underline: false };

// maxPending bounds an unfinished escape sequence: a longer one is not a
// sequence a job meant, and is dropped.
const maxPending = 64;

export class AnsiLog {
  // Finished lines keep their identity, so a list of them re-renders only
  // the line that changed.
  readonly lines: Line[] = [[]];
  private style: Style = { ...plain };
  private pending = "";
  private current: Segment[] = [];

  push(text: string): void {
    let s = this.pending + text;
    this.pending = "";
    let i = 0;
    let run = "";
    const flush = () => {
      if (run) this.append(run);
      run = "";
    };
    while (i < s.length) {
      const c = s[i];
      if (c === "\x1b") {
        flush();
        const used = this.escape(s, i);
        if (used === 0) {
          const rest = s.slice(i);
          if (rest.length <= maxPending) this.pending = rest;
          s = "";
          break;
        }
        i += used;
        continue;
      }
      if (c === "\n") {
        flush();
        this.newLine();
      } else if (c === "\r") {
        flush();
        // \r\n is a newline. A \r that ends the piece waits, since the next
        // piece may start with \n.
        if (i + 1 === s.length) this.pending = "\r";
        else if (s[i + 1] !== "\n") this.current = [];
      } else if (c >= " " || c === "\t") {
        run += c;
      }
      i++;
    }
    flush();
    this.lines[this.lines.length - 1] = this.current.slice();
  }

  // escape handles the sequence starting at s[i] and returns its length, or
  // 0 when it is not complete yet.
  private escape(s: string, i: number): number {
    if (i + 1 >= s.length) return 0;
    if (s[i + 1] === "[") {
      let j = i + 2;
      while (j < s.length && !(s.charCodeAt(j) >= 0x40 && s.charCodeAt(j) <= 0x7e)) j++;
      if (j >= s.length) return 0;
      if (s[j] === "m") this.sgr(s.slice(i + 2, j));
      return j - i + 1;
    }
    if (s[i + 1] === "]") {
      // OSC, such as a window title: up to BEL or ESC \.
      for (let j = i + 2; j < s.length; j++) {
        if (s[j] === "\x07") return j - i + 1;
        if (s[j] === "\x1b" && s[j + 1] === "\\") return j - i + 2;
      }
      return 0;
    }
    return 2;
  }

  private sgr(params: string): void {
    const codes = params === "" ? [0] : params.split(";").map((p) => Number(p) || 0);
    const st = this.style;
    for (let k = 0; k < codes.length; k++) {
      const n = codes[k];
      if (n === 0) Object.assign(st, plain);
      else if (n === 1) st.bold = true;
      else if (n === 2) st.dim = true;
      else if (n === 3) st.italic = true;
      else if (n === 4) st.underline = true;
      else if (n === 22) st.bold = st.dim = false;
      else if (n === 23) st.italic = false;
      else if (n === 24) st.underline = false;
      else if ((n >= 30 && n <= 37) || (n >= 90 && n <= 97)) st.fg = n;
      else if (n === 39) st.fg = 0;
      else if ((n >= 40 && n <= 47) || (n >= 100 && n <= 107)) st.bg = n;
      else if (n === 49) st.bg = 0;
      else if (n === 38 || n === 48) {
        // 256-colour and true-colour forms: skip their arguments.
        k += codes[k + 1] === 5 ? 2 : codes[k + 1] === 2 ? 4 : 0;
      }
    }
  }

  private className(): string {
    const st = this.style;
    const out: string[] = [];
    if (st.fg) out.push(`dash-ansi-${st.fg}`);
    if (st.bg) out.push(`dash-ansi-${st.bg}`);
    if (st.bold) out.push("dash-ansi-bold");
    if (st.dim) out.push("dash-ansi-dim");
    if (st.italic) out.push("dash-ansi-italic");
    if (st.underline) out.push("dash-ansi-underline");
    return out.join(" ");
  }

  private append(text: string): void {
    const style = this.className();
    const last = this.current[this.current.length - 1];
    if (last && last.style === style) {
      this.current[this.current.length - 1] = { text: last.text + text, style };
    } else {
      this.current.push({ text, style });
    }
  }

  private newLine(): void {
    this.lines[this.lines.length - 1] = this.current;
    this.current = [];
    this.lines.push([]);
  }
}
