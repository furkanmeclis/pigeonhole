import { describe, expect, it } from "vitest";

import { detectPlatform } from "./platform";

describe("detectPlatform", () => {
  it("reads WebView2 and WKWebView user agents", () => {
    expect(
      detectPlatform("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"),
    ).toBe("windows");
    expect(detectPlatform("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)")).toBe("macos");
    expect(detectPlatform("")).toBe("macos");
  });
});
