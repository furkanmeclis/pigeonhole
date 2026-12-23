import { describe, expect, it } from "vitest";

import { ApiError } from "./api";
import { contactId, errorText, formatPhone, isUsernameKeyError, looksLikeUsername } from "./util";

describe("formatPhone", () => {
  it("groups Turkish numbers and leaves others alone", () => {
    expect(formatPhone("+905550000010")).toBe("+90 555 000 00 10");
    expect(formatPhone("+14155550100")).toBe("+14155550100");
    expect(formatPhone("")).toBe("");
  });
});

describe("contacts by username", () => {
  it("tells usernames from numbers", () => {
    for (const s of ["demo.user", "@demo_1", " @x"]) expect(looksLikeUsername(s)).toBe(true);
    for (const s of ["+90 555 000 00 11", "905550000011", "(0555) 000-00-11"]) expect(looksLikeUsername(s)).toBe(false);
  });
  it("shows the number, or the username when it is hidden", () => {
    expect(contactId({ pn: "+905550000011", username: "demo.user" })).toBe("+90 555 000 00 11");
    expect(contactId({ pn: "", username: "demo.user" })).toBe("@demo.user");
  });
  it("names each lookup error", () => {
    const t = ((k: string) => k) as never;
    expect(errorText(new ApiError(400, "wa: username not found"), t)).toBe("errors.usernameNotFound");
    expect(errorText(new ApiError(400, "wa: invalid username"), t)).toBe("errors.badUsername");
    expect(errorText(new ApiError(400, "wa: username key missing or wrong"), t)).toBe("errors.usernameKey");
    expect(errorText(new ApiError(400, "wa: number is not on WhatsApp"), t)).toBe("errors.notOnWhatsApp");
    expect(isUsernameKeyError(new ApiError(400, "wa: username not found"))).toBe(false);
  });
});
