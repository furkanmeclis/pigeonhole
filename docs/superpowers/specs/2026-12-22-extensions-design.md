# Pigeonhole 0.0.2: extensions, voice transcription and video review

Status: draft for owner approval (22.12.2026).

## Intent

Make voice and video messages usable by agents without extra work. Agents can't listen to audio or
watch video; Pigeonhole turns them into text (and, optionally, frames) locally on the Mac, and hands
the result to the agent through the existing monitor. Everything is optional and off by default.

## Goals

- An extension system: each extension can be turned on and off from Settings → Extensions. With
  all extensions off, Pigeonhole behaves exactly like 0.0.1.
- Extension 1, **Voice transcription**: a voice message in an allowed chat is transcribed
  automatically as soon as it arrives.
- Extension 1 also covers **Video review**: for a video message, split off the audio, transcribe it
  with per-segment language detection along the timeline, and give the agent the video file and the
  timed transcript separately. Optional keyframes (see below).
- Monitor behaviour while an extension works: first an English "processing" event, then the
  enriched event.

## Non-goals

- Windows or Linux (Pigeonhole is macOS-only).
- Cloud transcription. Nothing leaves the Mac.
- Third-party or user-written extensions in 0.0.2: the system is internal (built-in extensions
  only), with a stable shape so it can open up later.
- Transcribing chats that are not in a project. Non-allowed chats are never decoded, stored or
  processed (same fail-closed gate as today).

## Approaches considered

| | Engine | Verdict |
|---|---|---|
| A | whisper.cpp (`whisper-cli`) + ffmpeg as external tools, found on the Mac or installed by the user | **Chosen.** Native C++, Metal on Apple Silicon, no Python, small app. |
| B | Bundle whisper.cpp and ffmpeg inside Pigeonhole | Rejected for 0.0.2: build/sign/maintain both ourselves; can be added later as an install option. |
| C | Apple Speech framework | Rejected: no language auto-detect, owner asked for Whisper. |

## Engine setup (owner decision)

Both ways are optional; the extension page shows a checklist (whisper-cli, ffmpeg, model):

1. **Already installed:** auto-detect `whisper-cli` and `ffmpeg` in Homebrew paths
   (`/opt/homebrew/bin`, `/usr/local/bin`) and `PATH`; or pick a binary with a file chooser.
   Show the detected version.
2. **Not installed:** Pigeonhole does not install anything itself. It shows the command to copy,
   e.g. `brew install whisper-cpp ffmpeg`, with a link to Homebrew's site if `brew` is missing, and
   a "Check again" button.
3. **Model:** choose from a list (tiny, base, small, medium, large-v3-turbo, with size, speed and
   quality notes and a recommendation by RAM). The model file is downloaded by Pigeonhole into
   `<home>/models/` from the official whisper.cpp model repository over HTTPS, with a progress bar,
   and verified against a pinned SHA-256 before use. A model the user already has can be selected
   from disk instead.

## Voice transcription

- Trigger: an audio/voice message (incoming or own) in a chat that is in at least one project where
  the extension is enabled.
- Pipeline: media download (existing) → ffmpeg to 16 kHz mono WAV in a private temp dir →
  `whisper-cli` with the chosen model, language `auto` or fixed → transcript stored with the message
  (new column/table) → temp files deleted.
- Settings: enabled projects (all/selected), language (auto or a fixed one), max duration (skip
  longer), model, concurrency (1 by default), keep transcripts with the message under the existing
  retention.
- Failures (tool missing, timeout, decode error) are recorded on the message and in the audit log,
  and the monitor gets a `transcript_failed` event; the original message is never blocked.

## Video review

- Trigger: a video message in an enabled project.
- ffmpeg extracts the audio; the audio is cut into segments (silence/VAD-based, max ~30 s);
  whisper detects the language per segment; the result is a timed transcript
  `[{start, end, lang, text}]`.
- The agent gets the video file path (existing media mechanism) and the timed transcript separately.
- **Keyframes (optional setting, off by default):** extract frames at scene changes plus one every
  N seconds (capped, e.g. 12 frames), saved as images the agent can open via `get_media`.

## Monitor and MCP contract

- When a voice/video message arrives and the extension will process it, the monitor first emits the
  message event with `processing: {"status": "pending", "kind": "transcript"}` and an English note:
  "Automatic transcription in progress, please wait for the transcript event."
- When done, a `transcript` event follows with the same `message_id` and `chat`, the text (or timed
  segments for video), detected language(s), model and duration; for video also `keyframes` ids
  when enabled.
- `get_history` returns the transcript with stored messages. New tool `get_transcript(message_id)`
  for on-demand re-reads; optional `transcribe(message_id)` to process an older message on request
  (rate-limited, audited).
- With the extension off, events look exactly like 0.0.1.

## UI

- Settings → Extensions: list with a toggle per extension and a detail page (checklist, install
  command, model picker and download, settings, a "Test with a sample" button).
- Messages/Activity: transcribed items show a small "transcript" badge; audit rows for
  transcription runs.
- Tray popover: a small line while jobs are running ("Transcribing 1 voice message…").

## Constraints

- Runs locally; no network except the model download from the pinned source.
- Subprocesses run with fixed argument lists (no shell), inside temp dirs with 0700, and time-outs.
- Version: lands in 0.0.2, after 0.0.1 is released. No tag until the owner says so.

## Left to the builder

Exact VAD/segmentation method, DB schema for transcripts, model checksums list, UI layout details.
