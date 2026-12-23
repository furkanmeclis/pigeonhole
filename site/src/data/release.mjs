// The version the site offers: the latest release published on GitHub. The Pages workflow looks it
// up and passes its tag in RELEASE_TAG. Without a tag the site says that nothing is released yet.
const TAG = process.env.RELEASE_TAG || "";
if (TAG && !/^v\d+\.\d+\.\d+(-[\w.]+)?$/.test(TAG)) throw new Error(`RELEASE_TAG is "${TAG}", not a tag like v0.0.1.`);

export const RELEASE = TAG.slice(1) || null;

/** Which texts the install section uses, and the buttons that lead to it. */
export const STATE = RELEASE ? "released" : "unreleased";

export const REPO = "https://github.com/furkanmeclis/pigeonhole";
export const RELEASES_URL = `${REPO}/releases/latest`;

/** The installers of that version, named as .github/workflows/release.yml names them. */
const installer = (name) => `${REPO}/releases/download/${TAG}/Pigeonhole_${RELEASE}_${name}`;
export const DOWNLOADS = RELEASE
  ? { silicon: installer("aarch64.dmg"), intel: installer("x64.dmg"), windows: installer("x64-setup.exe") }
  : {};
