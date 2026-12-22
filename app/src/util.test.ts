import { describe, expect, it } from "vitest";

import { formatPhone } from "./util";

describe("formatPhone", () => {
  it("groups Turkish numbers and leaves others alone", () => {
    expect(formatPhone("+905550000010")).toBe("+90 555 000 00 10");
    expect(formatPhone("+14155550100")).toBe("+14155550100");
    expect(formatPhone("")).toBe("");
  });
});
