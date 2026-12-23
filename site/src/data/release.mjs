// The version the site offers. Change it once that release is public on GitHub: the download
// buttons and the changelog page follow it.
export const RELEASE = "0.0.1";

export const REPO = "https://github.com/furkanmeclis/pigeonhole";
export const RELEASES_URL = `${REPO}/releases/latest`;

/** The installers of that version, named as .github/workflows/release.yml names them. */
const installer = (name) => `${REPO}/releases/download/v${RELEASE}/Pigeonhole_${RELEASE}_${name}`;
export const DOWNLOADS = {
  silicon: installer("aarch64.dmg"),
  intel: installer("x64.dmg"),
  windows: installer("x64-setup.exe"),
};
