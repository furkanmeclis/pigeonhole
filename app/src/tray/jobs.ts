// The tray's transcription progress line (SSE `jobs` from the transcription extension).

import type { TFunction } from "i18next";

export interface Jobs {
  running: number;
  queued: number;
}

/** "Transcribing 2 messages…", or null while nothing is running or waiting. */
export function jobsLine(j: Jobs, t: TFunction): string | null {
  const count = Math.max(0, j.running) + Math.max(0, j.queued);
  return count === 0 ? null : t("tray.transcribing", { count });
}
