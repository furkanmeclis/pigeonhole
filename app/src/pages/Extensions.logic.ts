// Pure helpers for the Extensions page (tested without React).

import { ApiError, type ModelRow, type RedactState, type TranscribeState } from "../api";

export interface Checklist {
  whisper: boolean;
  ffmpeg: boolean;
  model: boolean;
  ready: boolean;
}

/** What transcription still needs. A custom model counts once configured (the sidecar checks the file on save). */
export function checklist(s: TranscribeState): Checklist {
  const whisper = s.discovery.whisper.found;
  const ffmpeg = s.discovery.ffmpeg.found;
  const model =
    s.config.model === "custom" ? s.config.model_path !== "" : s.models.some((m) => m.id === s.config.model && m.present);
  return { whisper, ffmpeg, model, ready: whisper && ffmpeg && model };
}

/** Decimal units, as Finder shows them: 147951465 → "148 MB", 1624555275 → "1.6 GB". */
export function formatBytes(n: number): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = n;
  let i = 0;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  const s = i === 0 || v >= 100 ? String(Math.round(v)) : String(Math.round(v * 10) / 10);
  return `${s} ${units[i]}`;
}

/** i18n key for a model's label in the picker. */
export function modelLabelKey(m: ModelRow): string {
  return m.recommended ? "extensions.transcribe.model.recommended" : "extensions.transcribe.model.plain";
}

/** The `missing` items of a 409 setup_incomplete reply; [] for anything else. */
export function missingFromError(e: unknown): string[] {
  let status: unknown;
  let body: unknown;
  if (e instanceof ApiError) {
    status = e.status;
    body = e.body;
  } else if (e && typeof e === "object") {
    status = (e as { status?: unknown }).status;
    body = (e as { body?: unknown }).body;
  }
  if (status !== 409 || !body || typeof body !== "object") return [];
  const m = (body as { missing?: unknown }).missing;
  return Array.isArray(m) ? m.filter((x): x is string => typeof x === "string") : [];
}

/** Languages offered in the picker; anything else is typed in (2-3 letters). */
export const LANGUAGES = ["auto", "en", "tr", "de", "fr", "es", "ar", "ru"];

/** A valid language setting: "auto" or 2-3 lowercase letters. */
export function validLanguage(s: string): boolean {
  return s === "auto" || /^[a-z]{2,3}$/.test(s);
}

/** True for the masking extension's state (its SSE `extensions` payload carries id "redact"). */
export function isRedactState(p: unknown): p is RedactState {
  return !!p && typeof p === "object" && (p as { id?: unknown }).id === "redact";
}

/** Turns category `cat` on or off, keeping `order` (display order) and no duplicates. */
export function toggleCategory(current: string[], cat: string, on: boolean, order: string[]): string[] {
  const set = new Set(current);
  if (on) set.add(cat);
  else set.delete(cat);
  return order.filter((c) => set.has(c));
}
