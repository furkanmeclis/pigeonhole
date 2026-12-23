// The OS the app runs on, from the webview's user agent (WebView2 on Windows says "Windows NT";
// WKWebView on macOS says "Macintosh"). Pigeonhole ships for macOS and Windows.

export type Platform = "macos" | "windows";

export function detectPlatform(userAgent: string): Platform {
  return /Windows/i.test(userAgent) ? "windows" : "macos";
}

export const platform: Platform = detectPlatform(typeof navigator === "undefined" ? "" : navigator.userAgent);

export const isWindows = platform === "windows";

// Lets CSS adjust to the platform (html.platform-windows).
if (typeof document !== "undefined") document.documentElement.classList.add(`platform-${platform}`);
