import { describe, expect, it } from "vitest";

import { describeTarget, planContextMenu } from "./contextMenu";

const plain = { editable: false, readOnly: false, password: false, hasSelection: false };

describe("planContextMenu", () => {
  it("leaves events a component already handled alone", () => {
    expect(planContextMenu({ ...plain, editable: true }, { handled: true, debug: false, native: true })).toBe("skip");
  });
  it("offers Cut/Copy/Paste/Select All in an editable field", () => {
    expect(planContextMenu({ ...plain, editable: true }, { handled: false, debug: false, native: true })).toEqual({
      items: ["cut", "copy", "paste", "selectAll"],
    });
  });
  it("offers only Copy/Select All in a read-only field or on selected text", () => {
    const want = { items: ["copy", "selectAll"] };
    expect(planContextMenu({ ...plain, editable: true, readOnly: true }, { handled: false, debug: false, native: true })).toEqual(want);
    expect(planContextMenu({ ...plain, hasSelection: true }, { handled: false, debug: false, native: true })).toEqual(want);
  });
  it("never offers Cut or Copy in a password field", () => {
    expect(planContextMenu({ ...plain, editable: true, password: true, hasSelection: true }, { handled: false, debug: false, native: true })).toEqual({
      items: ["paste", "selectAll"],
    });
    expect(planContextMenu({ ...plain, editable: true, password: true, readOnly: true }, { handled: false, debug: false, native: true })).toBe("none");
  });
  it("shows no browser menu elsewhere in release builds, the WebKit one in debug", () => {
    expect(planContextMenu(plain, { handled: false, debug: false, native: true })).toBe("none");
    expect(planContextMenu(plain, { handled: false, debug: true, native: true })).toBe("default");
  });
  it("only suppresses the browser menu where native menus are off (popover)", () => {
    expect(planContextMenu({ ...plain, editable: true }, { handled: false, debug: false, native: false })).toBe("none");
    expect(planContextMenu({ ...plain, editable: true }, { handled: false, debug: true, native: false })).toBe("default");
  });
});

describe("describeTarget", () => {
  const el = (o: Record<string, unknown>) => o as unknown as Element;
  it("recognises text inputs, textareas and contenteditable", () => {
    expect(describeTarget(el({ tagName: "INPUT", type: "text" }), "").editable).toBe(true);
    expect(describeTarget(el({ tagName: "INPUT", type: "search" }), "").editable).toBe(true);
    expect(describeTarget(el({ tagName: "INPUT", type: "checkbox" }), "").editable).toBe(false);
    expect(describeTarget(el({ tagName: "TEXTAREA" }), "").editable).toBe(true);
    expect(describeTarget(el({ tagName: "DIV", isContentEditable: true }), "").editable).toBe(true);
    expect(describeTarget(el({ tagName: "INPUT", type: "text", readOnly: true }), "").readOnly).toBe(true);
    expect(describeTarget(el({ tagName: "INPUT", type: "password" }), "").password).toBe(true);
    expect(describeTarget(el({ tagName: "INPUT", type: "text" }), "").password).toBe(false);
    expect(describeTarget(el({ tagName: "INPUT", type: "text", disabled: true }), "").readOnly).toBe(true);
  });
  it("reports a non-blank selection", () => {
    expect(describeTarget(el({ tagName: "P" }), "hello").hasSelection).toBe(true);
    expect(describeTarget(el({ tagName: "P" }), "  ").hasSelection).toBe(false);
    expect(describeTarget(null, "").editable).toBe(false);
  });
});
