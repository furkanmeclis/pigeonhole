import { describe, expect, it } from "vitest";

import type { AuditEntry, Report } from "./api";
import { auditCSV, auditJSON, BOM, csvCell, csvFile, exportFileName, exportPathError, reportCSVFile, reportJSON, withExtension } from "./export";

const labels = { actor: (a: string) => a.toUpperCase(), action: (a: string) => `<${a}>`, result: (r: string) => r, target: (t: string) => (t ? `name:${t}` : "") };

describe("csvCell", () => {
  it("leaves plain values alone", () => {
    expect(csvCell("abc")).toBe("abc");
    expect(csvCell(42)).toBe("42");
    expect(csvCell("")).toBe("");
    expect(csvCell(null)).toBe("");
    expect(csvCell("Şahin Çağrı")).toBe("Şahin Çağrı");
  });
  it("quotes commas, quotes and line breaks", () => {
    expect(csvCell("a,b")).toBe('"a,b"');
    expect(csvCell('say "hi"')).toBe('"say ""hi"""');
    expect(csvCell("one\ntwo")).toBe('"one\ntwo"');
    expect(csvCell("one\r\ntwo")).toBe('"one\r\ntwo"');
  });
  it("defuses spreadsheet formulas", () => {
    expect(csvCell("=HYPERLINK(1)")).toBe("'=HYPERLINK(1)");
    expect(csvCell("+1")).toBe("'+1");
    expect(csvCell("-1")).toBe("'-1");
    expect(csvCell("@sum")).toBe("'@sum");
    expect(csvCell("\tx")).toBe("'\tx");
    expect(csvCell('=a,"b"')).toBe('"\'=a,""b"""');
    expect(csvCell(-1)).toBe("-1");
  });
});

describe("csvFile", () => {
  it("starts with a BOM and the header, CRLF line ends", () => {
    const f = csvFile([["a", "b"], [1, "x,y"]]);
    expect(f.startsWith(BOM + "a,b\r\n")).toBe(true);
    expect(f).toBe(`${BOM}a,b\r\n1,"x,y"\r\n`);
  });
});

const entries: AuditEntry[] = [
  { id: 2, ts: "2026-12-22T10:00:00Z", actor: "bot", action: "send_message", target: "90@s.whatsapp.net", result: "ok", detail: "message=ABC" },
  { id: 1, ts: "2026-12-22T09:00:00Z", actor: "=evil", action: "hello", target: "", result: "denied", detail: 'client "x", purpose=y' },
];

describe("audit export", () => {
  it("CSV has a header, one row per entry and safe cells", () => {
    const csv = auditCSV(entries, labels);
    const lines = csv.slice(1).trimEnd().split("\r\n");
    expect(lines[0]).toBe("time,actor,action,action_name,target,target_name,result,result_name,detail");
    expect(lines).toHaveLength(3);
    expect(lines[1]).toBe("2026-12-22T10:00:00Z,BOT,send_message,<send_message>,90@s.whatsapp.net,name:90@s.whatsapp.net,ok,ok,message=ABC");
    expect(lines[2]).toContain("'=EVIL");
    expect(lines[2]).toContain('"client ""x"", purpose=y"');
  });
  it("JSON keeps raw values, names and the filter", () => {
    const j = JSON.parse(auditJSON(entries, labels, { actor: "", action: "hello", target: "" }, new Date("2026-12-22T12:00:00Z")));
    expect(j.kind).toBe("pigeonhole.activity");
    expect(j.count).toBe(2);
    expect(j.filter.action).toBe("hello");
    expect(j.entries[0]).toMatchObject({ id: 2, actor: "bot", action_name: "<send_message>", target_name: "name:90@s.whatsapp.net" });
    expect(Object.keys(j.entries[0]).sort()).toEqual(["action", "action_name", "actor", "actor_name", "detail", "id", "result", "target", "target_name", "time"]);
  });
});

const rep: Report = {
  from: "2026-12-22T00:00:00Z",
  to: "2026-12-23T00:00:00Z",
  bucket: "hour",
  totals: { agents: 1, calls: 3, read: 1, sent: 2, reactions: 0, mark_read: 0, alerts: 0, denied: 0, quiet_refused: 0, queued: 0, transcriptions: 0, masked: 0 },
  buckets: [{ start: "2026-12-22T09:00:00Z", read: 1, sent: 2, reactions: 0, alerts: 0, denied: 0 }],
  agents: [{ name: "bot", calls: 3, read: 1, sent: 2, reactions: 0, denied: 0, masked: 0, last: "x", series: [3] }],
  chats: [{ chat: "1@s.whatsapp.net", read: 1, sent: 2, reactions: 0, alerts: 0, calls: 3, last: "x" }],
};

describe("report export", () => {
  it("CSV file has a BOM and every section with its header", () => {
    const csv = reportCSVFile(rep, () => "Ayşe, Ltd");
    expect(csv.startsWith(`${BOM}metric,value\r\n`)).toBe(true);
    expect(csv).toContain("\r\n\r\nstart,read,sent");
    expect(csv).toContain("agent,calls,read");
    expect(csv).toContain('"Ayşe, Ltd",1@s.whatsapp.net,1,2');
  });
  it("JSON has the range, counts and chat names", () => {
    const j = JSON.parse(reportJSON(rep, () => "Ayşe", new Date()));
    expect(j.kind).toBe("pigeonhole.report");
    expect(j.totals.sent).toBe(2);
    expect(j.chats[0].name).toBe("Ayşe");
  });
});

describe("export paths", () => {
  it("suggests a dated file name", () => {
    expect(exportFileName("activity", "csv", new Date(2026, 0, 5))).toBe("pigeonhole-activity-2026-01-05.csv");
    expect(exportFileName("report", "json", new Date(2026, 11, 22))).toBe("pigeonhole-report-2026-12-22.json");
  });
  it("adds a missing extension", () => {
    expect(withExtension("/tmp/a", "csv")).toBe("/tmp/a.csv");
    expect(withExtension("/tmp/a.CSV", "csv")).toBe("/tmp/a.CSV");
  });
  it("accepts absolute .csv and .json paths on macOS and Windows", () => {
    expect(exportPathError("/Users/me/Desktop/a.csv")).toBeNull();
    expect(exportPathError("C:\\Users\\me\\a.json")).toBeNull();
    expect(exportPathError("\\\\server\\share\\a.csv")).toBeNull();
  });
  it("rejects relative paths, other extensions and bare extensions", () => {
    expect(exportPathError("a.csv")).toBe("not-absolute");
    expect(exportPathError("../a.csv")).toBe("not-absolute");
    expect(exportPathError("/tmp/a.txt")).toBe("bad-extension");
    expect(exportPathError("/tmp/a.csv.exe")).toBe("bad-extension");
    expect(exportPathError("/tmp/.csv")).toBe("bad-extension");
    expect(exportPathError("/tmp/")).toBe("bad-extension");
  });
});
