# Pigeonhole 0.0.2 Extensions (Voice Transcription + Video Review) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an internal, off-by-default extension system to Pigeonhole and ship its first extension, which transcribes voice/audio messages and reviews video messages (timed, per-segment-language transcript, optional keyframes) locally with whisper.cpp + ffmpeg, then delivers the result to agents through the existing monitor and new MCP tools.

**Architecture:** A new Go package tree `sidecar/internal/ext` holds the extension registry and config. `sidecar/internal/ext/transcribe` holds tool discovery, a no-shell subprocess runner, the model catalog/downloader, the audio/video engine and a job manager. The manager hooks into `wa.Pipeline` *after* the gate and `SaveMessage` (so only allowed, stored messages are ever touched). It stores results in a new `transcripts` table and publishes `transcript` / `transcript_failed` events through `monitor.Hub`. The control API exposes config, checks, model download and a self-test. The React UI gets an Extensions page, Activity badges and a tray line.

**Tech Stack:** Go 1.26 (stdlib `os/exec`, `crypto/sha256`, `net/http`; `golang.org/x/sys/unix` promoted to a direct dependency), SQLite via `modernc.org/sqlite`, `github.com/modelcontextprotocol/go-sdk`, external `whisper-cli` (Homebrew `whisper-cpp`) and `ffmpeg`, macOS `/usr/bin/say` for the self-test, Tauri 2 (+ `tauri-plugin-dialog`, `tauri-plugin-opener`), React 19 + Astryx, i18next (en/tr), vitest.

**Spec:** `wa-gate/docs/superpowers/specs/2026-12-22-extensions-design.md` (approved, binding). Code repo: `pigeonhole-ui` (branch `feat/ui`). All paths below are relative to the `pigeonhole-ui` repo root.

## Global Constraints

- macOS only. Nothing leaves the Mac except the model download from the pinned source (huggingface.co, which redirects to `*.hf.co`).
- Every extension is **off by default**. With all extensions off, MCP events, `get_history` output and tool behaviour are byte-for-byte what 0.0.1 produces. New `model.Event` fields are pointers with `omitempty`.
- Fail-closed gate is untouched. Transcription hangs off the post-gate pipeline only (after `Gate.Projects` returned ≥1 project and `SaveMessage` succeeded). Non-allowed chats are never decoded, downloaded, stored or processed.
- Results are published to the chat's projects *as of publish time* (`Gate.Projects` re-evaluated), never to the projects captured at enqueue time.
- Subprocesses: `exec.CommandContext` with a fixed argv (no shell, no string interpolation into a shell), `Setpgid` + kill of the whole process group on cancel/timeout, `WaitDelay` 2 s, env `PATH=/usr/bin:/bin`, `LC_ALL=C`, `HOME=<pigeonhole home>`, stdout/stderr each capped at 1 MiB.
- Temp work: `os.MkdirTemp(<home>/tmp, "tx-*")` with mode 0700, removed with `os.RemoveAll` in a `defer`; on startup every `<home>/tmp/tx-*` left over is removed. Files 0600.
- Models: `<home>/models/` (0700), files 0600; download over HTTPS only, from the pinned revision below, verified against the pinned SHA-256 and size before the atomic rename into place.
- Engine discovery order for `whisper-cli` and `ffmpeg`: configured path → `/opt/homebrew/bin/<name>` → `/usr/local/bin/<name>` → `exec.LookPath(<name>)`.
- Pigeonhole never installs tools. Install command shown: `brew install` + the missing formulae among `whisper-cpp` and `ffmpeg`; if `brew` is not found at `/opt/homebrew/bin/brew` or `/usr/local/bin/brew`, also link `https://brew.sh`.
- Monitor processing note, verbatim: `Automatic transcription in progress, please wait for the transcript event.`
- Video segmentation: silence-based cut points, max segment 30 s.
- Keyframes off by default; cap 12 frames per video.
- Concurrency default 1 (range 1–4). Transcripts follow message retention (`retention_messages_days`).
- Audit: every transcription run, every config change, every model download and every agent call to the new tools writes one audit row.
- Version bump to 0.0.2 is the last task. Never create a tag or a release.
- i18n: every new UI string exists in both `app/src/i18n/locales/en.json` and `tr.json` (enforced by `app/src/i18n/i18n.test.ts`).
- Agent-facing text (tool descriptions, errors, notes) is English and never contains message content.
- Do not depend on agent-token internals (an OAuth-style agent approval change lands on `feat/ui` before this plan runs). Use only `call.agent.ID`, `call.agent.Name`, `call.agent.CanWrite` and the existing `tool(...)` / `agentProjectIDs` / `resolveMessage` helpers in `mcpserver`.

### Pinned model catalog (verified 2026-12-22 against `https://huggingface.co/api/models/ggerganov/whisper.cpp/tree/<rev>`)

Revision: `5359861c739e955e79d9a303bcbc70fb988958b1`. URL: `https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/<file>`.

| id | file | size (bytes) | sha256 |
|---|---|---|---|
| tiny | ggml-tiny.bin | 77691713 | be07e048e1e599ad46341c8d2a135645097a538221678b7acdd1b1919c6e1b21 |
| base | ggml-base.bin | 147951465 | 60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe |
| small | ggml-small.bin | 487601967 | 1be3a9b2063867b937e64e2ec7483364a79917e157fa98c5d94b5c1fffea987b |
| medium | ggml-medium.bin | 1533763059 | 6c14d5adee5f86394037b4e4e8b59f1673b6cee10e3cf0b11bbdbee79c156208 |
| large-v3-turbo | ggml-large-v3-turbo.bin | 1624555275 | 1fc70f774d38eb169993ac391eea357ef47c88757ef72ee5943879b7e8e2bc69 |

The implementer re-checks these once with `curl -s https://huggingface.co/api/models/ggerganov/whisper.cpp/tree/5359861c739e955e79d9a303bcbc70fb988958b1` (fields `size`, `lfs.oid`) before committing Task 3. If anything differs, stop and report; do not "fix" a hash by downloading and hashing a file.

## Review Focus

1. A message revoked (deleted for everyone) while its job is queued or running → no `transcript` event is published, the transcript row and any keyframe files are gone (Task 6 `TestManager_RevokedBeforeRunSkips`, Task 1 `TestTranscripts_RevokeDeletesTranscript`).
2. A chat removed from its project (or project archived) while a job runs → the result is not published to that project; if the chat is in no project any more the transcript is discarded (Task 6 `TestManager_MembershipLostDropsResult`).
3. `whisper-cli` hangs, or floods stdout → the job ends at its timeout, the whole child process group is killed, memory stays bounded (Task 2 `TestRun_TimeoutKillsGroup`, `TestRun_OutputCapped`).
4. Model download interrupted, redirected off-host, or hash mismatch → nothing at the final model path, the partial file removed, a clear error in the UI (Task 3 `TestDownload_HashMismatchLeavesNothing`, `TestDownload_RejectsForeignRedirect`).
5. Sidecar restart with jobs pending, or the extension switched off with jobs queued → pending jobs are requeued exactly once on start; switching off cancels queued jobs and records them as `cancelled` without a monitor flood (Task 6 `TestManager_RequeuesPendingOnStart`, `TestManager_DisableCancelsQueued`).

---

## File Structure

```
sidecar/
  internal/model/event.go                     + Processing, Transcript, Segment, Keyframe; Event.Processing/Transcript
  internal/store/migrations/00N_transcripts.sql   N = next free number at execution time
  internal/store/transcripts.go               transcripts CRUD, attach to events, pending list
  internal/store/messages.go                  attach transcripts in History/MessagesAfter/MessageByID; revoke + retention cleanup
  internal/ext/ext.go                         Extension registry (ids, enabled flags), config load/save
  internal/ext/transcribe/config.go           Config + Validate + defaults
  internal/ext/transcribe/run.go              no-shell subprocess runner
  internal/ext/transcribe/discover.go         whisper-cli / ffmpeg / brew discovery + version probe
  internal/ext/transcribe/models.go           pinned catalog, RAM recommendation, downloader, custom model check
  internal/ext/transcribe/engine.go           audio: convert + whisper; video: silence plan, segments, keyframes
  internal/ext/transcribe/manager.go          queue, workers, pipeline hook, publish, audit, jobs status
  internal/ext/transcribe/testdata/fake-ffmpeg, fake-whisper-cli, fake-say   (POSIX sh, chmod 0755)
  internal/wa/pipeline.go                     Enricher hook; history ingest passes live=false
  internal/wa/normalize_media.go              MediaSeconds(kind, raw) helper
  internal/mcpserver/{server.go,tools.go}     get_transcript, transcribe, get_media keyframe, hello extensions
  internal/mcpserver/transcribe_test.go
  internal/control/extensions.go              /api/extensions* handlers, SSE jobs/model_download
  internal/control/extensions_test.go
  internal/app/app.go                         wiring, tmp cleanup, requeue on start
app/
  src/api.ts                                  extension types + calls
  src/pages/Extensions.tsx                    list + transcription detail page
  src/pages/Extensions.logic.ts(+.test.ts)    pure helpers (checklist state, install command, recommendation label)
  src/App.tsx                                 nav item "extensions"
  src/pages/Audit.tsx, Audit.actions.ts       new actions + transcript badge
  src/tray/TrayPanel.tsx                      "Transcribing N…" line
  src/i18n/locales/{en,tr}.json
  src-tauri/{Cargo.toml,src/lib.rs,capabilities/default.json}, package.json   dialog + opener plugins
```

---

### Task 1: Event model and transcript storage

**Files:**
- Modify: `sidecar/internal/model/event.go`
- Create: `sidecar/internal/store/migrations/00N_transcripts.sql` (use the next free number; Task 18's auth change may already have taken 003)
- Create: `sidecar/internal/store/transcripts.go`
- Modify: `sidecar/internal/store/messages.go` (History, MessagesAfter, MessageByID, saveMutation revoke, Retain)
- Test: `sidecar/internal/store/transcripts_test.go`, `sidecar/internal/model/event_test.go`

**Interfaces:**
- Produces (model):
  ```go
  type Processing struct {
      Status string `json:"status"` // "pending"
      Kind   string `json:"kind"`   // "transcript"
      Note   string `json:"note"`
  }
  type Segment  struct { Start float64 `json:"start"`; End float64 `json:"end"`; Lang string `json:"lang"`; Text string `json:"text"` }
  type Keyframe struct { Index int `json:"index"`; AtS float64 `json:"at_s"` }
  type Transcript struct {
      Status    string     `json:"status"`              // done | failed | cancelled
      Text      string     `json:"text,omitempty"`
      Segments  []Segment  `json:"segments,omitempty"`  // video only
      Languages []string   `json:"languages,omitempty"`
      Model     string     `json:"model,omitempty"`
      DurationS float64    `json:"duration_s,omitempty"`
      Keyframes []Keyframe `json:"keyframes,omitempty"`
      Error     string     `json:"error,omitempty"`     // tool_missing|model_missing|timeout|decode_error|too_long|download_failed|interrupted|cancelled
  }
  // on Event:
  Processing *Processing `json:"processing,omitempty"`
  Transcript *Transcript `json:"transcript,omitempty"`
  ```
  Event types added: `"transcript"`, `"transcript_failed"` (ID = the media message id).
- Produces (store):
  - `(*DB) PutTranscriptPending(ctx, chat, id, kind string, now time.Time) (created bool, err error)` — inserts `pending`; `created=false` if a row exists (any status).
  - `(*DB) SetTranscriptPending(ctx, chat, id, kind string, now time.Time) error` — force a row back to pending (used by the `transcribe` tool).
  - `(*DB) FinishTranscript(ctx, chat, id string, t model.Transcript, keyframeDir string, now time.Time) error` — no-op returning `store.ErrNotFound` (existing sentinel, or add one) if the message row is gone or revoked.
  - `(*DB) Transcript(ctx, chat, id string) (model.Transcript, bool, error)` — `ok=false` when absent or still pending.
  - `(*DB) PendingTranscripts(ctx) ([]TranscriptKey, error)`; `type TranscriptKey struct{ Chat, ID, Kind string }`.
  - `(*DB) DeleteTranscript(ctx, chat, id string) error` (also removes `keyframe_dir` if inside mediaDir).

- [ ] **Step 1: Write the failing tests**

```go
func TestEvent_JSONUnchangedWithoutExtension(t *testing.T) {
    ev := model.Event{ID: "A", Chat: "905@s.whatsapp.net", Sender: "905@s.whatsapp.net", TS: time.Unix(0, 0).UTC(), Type: "audio",
        Media: &model.Media{Kind: "voice", Mime: "audio/ogg", Size: 10}}
    b, _ := json.Marshal(ev)
    // golden 0.0.1 shape: no "processing", no "transcript" keys
    if strings.Contains(string(b), "processing") || strings.Contains(string(b), "transcript") { t.Fatal(string(b)) }
}

func TestTranscripts_PendingThenDone(t *testing.T)            // PutTranscriptPending created=true, second call created=false; Transcript ok=false while pending; FinishTranscript done → Transcript returns Text, Languages ["tr"], Model "base"
func TestTranscripts_HistoryAttachesDone(t *testing.T)        // History and MessagesAfter and MessageByID return ev.Transcript != nil only for status done/failed; pending → nil
func TestTranscripts_RevokeDeletesTranscript(t *testing.T)    // SaveMessage(revoke) on the target → Transcript ok=false, keyframe dir under mediaDir removed
func TestTranscripts_RetentionCascades(t *testing.T)          // Retain with msg older than retention → transcripts row gone (FK cascade), keyframe dir removed
func TestTranscripts_FinishOnMissingMessage(t *testing.T)     // FinishTranscript for unknown (chat,id) → ErrNotFound, nothing stored
func TestTranscripts_KeyframeDirOutsideMediaNeverDeleted(t *testing.T) // keyframe_dir "/tmp/x" → DeleteTranscript leaves it
```

- [ ] **Step 2: Run and see them fail**

Run: `cd sidecar && go test ./internal/model/ ./internal/store/ -run 'Transcripts|JSONUnchanged' -count=1`
Expected: FAIL (undefined fields / functions).

- [ ] **Step 3: Migration**

```sql
CREATE TABLE transcripts (
  chat_jid TEXT NOT NULL,
  id TEXT NOT NULL,
  kind TEXT NOT NULL,                 -- audio | video
  status TEXT NOT NULL,               -- pending | done | failed | cancelled
  body TEXT NOT NULL DEFAULT '{}',    -- JSON of model.Transcript
  keyframe_dir TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (chat_jid, id),
  FOREIGN KEY (chat_jid, id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE
);
CREATE INDEX transcripts_status ON transcripts(status);
```

- [ ] **Step 4: Implement `transcripts.go` and the messages.go hooks**

Attach transcripts after scanning with one `SELECT … WHERE (chat_jid,id) IN (…) AND status!='pending'` per call (not per row). In `saveMutation` revoke branch, collect `keyframe_dir` and delete the transcript row in the same transaction; remove the dir after commit via `removeFiles`-style helper restricted to `mediaDir`. In `Retain`, collect `keyframe_dir` of transcripts whose message is being deleted before the `DELETE FROM messages`.

- [ ] **Step 5: Run tests**

Run: `cd sidecar && go test ./internal/... -count=1`
Expected: PASS (all existing store tests still pass).

- [ ] **Step 6: Commit**

```bash
git add sidecar/internal/model sidecar/internal/store
git commit -m "feat(sidecar): transcript storage and event fields"
```

---

### Task 2: Subprocess runner and tool discovery

**Files:**
- Create: `sidecar/internal/ext/transcribe/run.go`, `discover.go`
- Create: `sidecar/internal/ext/transcribe/testdata/fake-ffmpeg`, `fake-whisper-cli`, `fake-say`
- Test: `sidecar/internal/ext/transcribe/run_test.go`, `discover_test.go`

**Interfaces:**
- Produces:
  - `type Runner struct{ Home string }` and `func (r Runner) Run(ctx context.Context, bin string, args []string, timeout time.Duration) (stdout, stderr []byte, err error)`; `ErrTimeout` sentinel; non-zero exit → `*ExitError{Code int; Stderr string /* last 512 bytes */}`.
  - `type Tool struct{ Name, Path, Version string; Found bool }`
  - `type Discovery struct{ Whisper, FFmpeg Tool; Brew bool; InstallCommand string }`
  - `func Discover(ctx context.Context, r Runner, whisperPath, ffmpegPath string) Discovery`
  - `func ValidateBinary(path string) error` — absolute, regular file, executable by owner, not a directory, resolves symlinks.
  - Package vars for tests: `var searchDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}`, `var brewPaths = []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"}`.

- [ ] **Step 1: Write the fake tools**

`testdata/fake-ffmpeg` (sh): `-version` → prints `ffmpeg version 7.1-fake`; if an arg contains `silencedetect` → prints to stderr the lines in `$FAKE_SILENCE` (default `[silencedetect @ 0x0] silence_start: 12.0\n[silencedetect @ 0x0] silence_end: 12.6`); if an arg contains `showinfo` → writes `$FAKE_FRAMES` (default 3) files `NN.jpg` into the dir of the last arg pattern and prints `pts_time:<t>` lines; else if last arg ends `.wav` → `head -c $((44 + 32000 * ${FAKE_WAV_SECONDS:-5})) /dev/zero > "$last"`. `FAKE_EXIT`, `FAKE_SLEEP` honoured first.
`testdata/fake-whisper-cli` (sh): `-h` → prints `usage: whisper-cli [options] file0 file1 ...` and `-m FNAME, --model FNAME`; finds the value after `-of`, writes `$FAKE_WHISPER_JSON` (path to a canned file) or a default `{"result":{"language":"${FAKE_LANG:-tr}"},"transcription":[{"offsets":{"from":0,"to":2000},"text":" Merhaba dünya"}]}` to `<of>.json`. Honours `FAKE_EXIT`, `FAKE_SLEEP`, `FAKE_FLOOD` (`yes | head -c 5000000`).
`testdata/fake-say`: writes 1 byte to the path after `-o`.

- [ ] **Step 2: Write the failing tests**

```go
func TestRun_FixedArgvNoShell(t *testing.T)      // arg "a b; rm -rf x" reaches the child as one argv element (fake echoes $1 to stdout)
func TestRun_TimeoutKillsGroup(t *testing.T)     // FAKE_SLEEP=30, timeout 300ms → ErrTimeout within 3s; the grandchild sleep pid is gone (fake writes its pid to a file)
func TestRun_OutputCapped(t *testing.T)          // FAKE_FLOOD=1 → len(stdout) <= 1<<20, err nil
func TestRun_MinimalEnv(t *testing.T)            // child sees PATH=/usr/bin:/bin and no PIGEONHOLE_* / token vars
func TestDiscover_OrderConfiguredFirst(t *testing.T)  // configured path wins over searchDirs; version "7.1-fake" parsed from ffmpeg -version first line
func TestDiscover_MissingBuildsInstallCommand(t *testing.T) // whisper missing, ffmpeg found → InstallCommand "brew install whisper-cpp"; both missing → "brew install whisper-cpp ffmpeg"; Brew=false when brewPaths absent
func TestValidateBinary_RejectsDirAndNonExec(t *testing.T)
```

- [ ] **Step 3: Run and see them fail**

Run: `cd sidecar && go test ./internal/ext/transcribe/ -count=1`
Expected: FAIL (package missing).

- [ ] **Step 4: Implement**

Runner: `exec.CommandContext` with a `context.WithTimeout`; `SysProcAttr{Setpgid: true}`; `cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }`; `cmd.WaitDelay = 2*time.Second`; stdout/stderr through a capped writer (keeps first 1 MiB, discards the rest). Map `ctx.Err()==DeadlineExceeded` to `ErrTimeout`. Version probe: ffmpeg `-version` (first line, token after `version`); whisper-cli `-h` with 10 s timeout, Found when output contains `--model`; Version `""` (whisper-cli has no stable version flag; UI shows "installed").

- [ ] **Step 5: Run tests**

Run: `cd sidecar && go test -race ./internal/ext/transcribe/ -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add sidecar/internal/ext/transcribe
git commit -m "feat(sidecar): no-shell runner and whisper/ffmpeg discovery"
```

---

### Task 3: Model catalog, RAM recommendation and verified download

**Files:**
- Create: `sidecar/internal/ext/transcribe/models.go`
- Modify: `sidecar/go.mod` (`golang.org/x/sys` direct)
- Test: `sidecar/internal/ext/transcribe/models_test.go`

**Interfaces:**
- Produces:
  - `type ModelInfo struct{ ID, File, SHA256 string; Size int64; Speed, Quality string /* "fastest|fast|medium|slow", "basic|good|better|best" */ }`
  - `var Catalog = []ModelInfo{…}` (exact table from Global Constraints; Speed/Quality: tiny fastest/basic, base fast/good, small medium/better, medium slow/best, large-v3-turbo medium/best).
  - `const ModelRevision = "5359861c739e955e79d9a303bcbc70fb988958b1"`; `func ModelURL(m ModelInfo) string`.
  - `func RAMBytes() uint64` (`unix.SysctlUint64("hw.memsize")`, 0 on error).
  - `func Recommend(ram uint64) string` — `< 8 GiB` → `base`; `< 16 GiB` → `small`; else `large-v3-turbo`; `ram==0` → `base`.
  - `type Downloader struct{ Client *http.Client; Dir string; BaseURL string /* tests */ }`
  - `func (d *Downloader) Download(ctx context.Context, m ModelInfo, progress func(done, total int64)) (path string, err error)`
  - `func ModelPath(dir string, m ModelInfo) string`; `func Present(dir string, m ModelInfo) bool` (file exists with exact Size; hash verified only at download time and stored in a `<file>.ok` marker containing the sha).
  - `func CheckCustomModel(path string) error` — absolute, regular, ≥ 1 MiB, first 4 bytes `lmgg` (ggml magic 0x67676d6c little-endian) or `GGUF`.

- [ ] **Step 1: Write the failing tests** (httptest TLS server; `BaseURL` points at it)

```go
func TestCatalog_PinnedValues(t *testing.T)            // 5 entries; base.SHA256 == "60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe"; base.Size == 147951465; ModelURL(base) == "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-base.bin"
func TestRecommend(t *testing.T)                       // 4GiB→base, 8GiB→small, 16GiB→large-v3-turbo, 0→base
func TestDownload_OKAtomicRename0600(t *testing.T)     // test model with sha of served bytes → file at ModelPath, mode 0600, dir 0700, progress final call done==total
func TestDownload_HashMismatchLeavesNothing(t *testing.T) // served bytes differ → error contains "checksum", no file at ModelPath, no *.part left
func TestDownload_SizeMismatchAborts(t *testing.T)     // server sends more than Size → aborted early (io.LimitReader Size+1), nothing left
func TestDownload_CancelRemovesPart(t *testing.T)      // ctx cancelled mid-stream → ctx error, no .part
func TestDownload_RejectsForeignRedirect(t *testing.T) // redirect to http:// or to evil.example → error, no file
func TestCheckCustomModel(t *testing.T)                // "lmgg"+pad OK; "GGUF" OK; random bytes → error; relative path → error
```

- [ ] **Step 2: Run and see them fail**

Run: `cd sidecar && go test ./internal/ext/transcribe/ -run 'Catalog|Recommend|Download|CustomModel' -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement**

`CheckRedirect`: allow only `https` and hosts `huggingface.co`, `*.huggingface.co`, `*.hf.co` (production); tests inject `Client` whose CheckRedirect allows the test host. Stream to `os.CreateTemp(Dir, "."+file+".part-*")` (0600), hash while writing, compare size and SHA-256, `Sync`, `Rename`, then write the `.ok` marker. Concurrent downloads of the same model: second call returns `ErrDownloadRunning`.

- [ ] **Step 4: Run tests, then commit**

Run: `cd sidecar && go test -race ./internal/ext/transcribe/ -count=1` → PASS.

```bash
git add sidecar/go.mod sidecar/go.sum sidecar/internal/ext/transcribe/models*.go
git commit -m "feat(sidecar): pinned whisper model catalog and verified download"
```

---

### Task 4: Transcription engine (audio, video segments, keyframes)

**Files:**
- Create: `sidecar/internal/ext/transcribe/engine.go`
- Create: `sidecar/internal/ext/transcribe/testdata/whisper-segments.json` (canned multi-segment output)
- Test: `sidecar/internal/ext/transcribe/engine_test.go`, `engine_integration_test.go`

**Interfaces:**
- Consumes: `Runner`, `Tool` (Task 2); `model.Transcript`, `model.Segment`, `model.Keyframe` (Task 1).
- Produces:
  - `type Engine struct{ Runner Runner; Whisper, FFmpeg, Model, ModelID string; Threads int }`
  - `type Job struct{ Input string; Kind string /* "audio"|"video" */; Language string /* "auto" or code */; MaxSeconds int; Keyframes bool; KeyframeEveryS int; KeyframeDir string }`
  - `func (e *Engine) Transcribe(ctx context.Context, j Job) (model.Transcript, error)` — errors are `*JobError{Code string}` with the Code set from the `Transcript.Error` vocabulary.
  - `func planSegments(silences []silence, total, max float64) [][2]float64` — pure. `type silence struct{ Start, End float64 }`.
  - `func parseSilences(stderr []byte) []silence`; `func parseWhisperJSON(b []byte, offset float64) (lang string, segs []model.Segment, err error)`.

Fixed argv (`<tmp>` is the 0700 job dir):
- convert: `ffmpeg -nostdin -hide_banner -loglevel error -y -i <in> -t <MaxSeconds+1> -vn -ac 1 -ar 16000 -c:a pcm_s16le <tmp>/audio.wav` (timeout 120 s). Duration = `(size-44)/32000`; `> MaxSeconds` → `too_long`.
- whisper: `whisper-cli -m <model> -f <wav> -l <lang> -t <threads> -np -oj -of <tmp>/out` (timeout `120s + 3×duration`, max 30 min); read `<tmp>/out.json`.
- silence: `ffmpeg -nostdin -hide_banner -i <wav> -af silencedetect=noise=-35dB:d=0.4 -f null -` (stderr parsed).
- segment: `ffmpeg -nostdin -hide_banner -loglevel error -y -ss <start> -t <dur> -i <wav> -c copy <tmp>/seg-NN.wav`, then whisper with `-l auto` per segment (language detection per segment even if the config language is fixed? **No:** a fixed config language is passed through; `auto` detects per segment).
- keyframes: `ffmpeg -nostdin -hide_banner -i <in> -vf select='gt(scene\,0.4)+isnan(prev_selected_t)+gte(t-prev_selected_t\,<N>)',showinfo -vsync vfr -frames:v 12 -q:v 4 <KeyframeDir>/%02d.jpg` (argv element, not shell-quoted; timeout 120 s); times from `pts_time:` in stderr.

Segmentation algorithm (`planSegments`): walk from 0; the cut point is the midpoint of the last silence whose midpoint lies in `(start, start+max]`; if none, cut hard at `start+max`; drop segments shorter than 0.3 s; last segment ends at `total`.

- [ ] **Step 1: Write the failing tests**

```go
func TestPlanSegments(t *testing.T) {
    got := planSegments([]silence{{12, 12.6}, {40, 41}, {70, 70.4}}, 85, 30)
    want := [][2]float64{{0, 12.3}, {12.3, 40.5}, {40.5, 70.2}, {70.2, 85}}
    // compare with 0.01 tolerance
}
func TestPlanSegments_NoSilenceHardCuts(t *testing.T)   // nil, 65, 30 → {0,30},{30,60},{60,65}
func TestParseWhisperJSON_Offsets(t *testing.T)         // offsets.from 1500 + offset 12.3 → Start 13.8; text trimmed
func TestEngine_AudioFakeTools(t *testing.T)            // fake tools → Transcript{Status:"done", Text:"Merhaba dünya", Languages:["tr"], Model:"base", DurationS:5}
func TestEngine_TooLong(t *testing.T)                   // FAKE_WAV_SECONDS=700, MaxSeconds 600 → JobError{Code:"too_long"}, whisper never run (fake whisper writes a marker file)
func TestEngine_WhisperExitIsDecodeError(t *testing.T)  // FAKE_EXIT=1 on whisper → Code "decode_error"
func TestEngine_TimeoutCode(t *testing.T)               // FAKE_SLEEP on whisper with tiny timeout override → Code "timeout"
func TestEngine_VideoSegmentsAndLanguages(t *testing.T) // FAKE_WAV_SECONDS=45, one silence at 20 → 2 segments; FAKE_LANG via per-call file gives "tr","en" → Languages ["tr","en"] (dedup, order of first appearance)
func TestEngine_KeyframesCapped(t *testing.T)           // FAKE_FRAMES=20 → at most 12 Keyframes, files 0600 in KeyframeDir
func TestEngine_TempDirRemoved(t *testing.T)            // after success and after failure, <home>/tmp has no tx-* entries
```

`engine_integration_test.go`: build tag-free, `t.Skip` unless `PIGEONHOLE_IT_WHISPER=1`; uses real tools from `Discover`, a model path from `PIGEONHOLE_IT_MODEL`, and a sample made with `/usr/bin/say -o <tmp>/s.aiff "Pigeonhole transcription test"`; asserts `strings.Contains(strings.ToLower(Text), "transcription")`.

- [ ] **Step 2: Run and see them fail**

Run: `cd sidecar && go test ./internal/ext/transcribe/ -run 'Plan|Parse|Engine' -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement `engine.go`** (timeouts are struct fields with the defaults above so tests can shrink them).

- [ ] **Step 4: Run tests**

Run: `cd sidecar && go test -race ./internal/ext/transcribe/ -count=1` → PASS. Locally, if tools exist: `PIGEONHOLE_IT_WHISPER=1 PIGEONHOLE_IT_MODEL=<path> go test ./internal/ext/transcribe/ -run Integration -v` → PASS.

- [ ] **Step 5: Commit**

```bash
git add sidecar/internal/ext/transcribe
git commit -m "feat(sidecar): whisper engine for voice and video with silence segmentation"
```

---

### Task 5: Extension registry and validated config

**Files:**
- Create: `sidecar/internal/ext/ext.go`, `sidecar/internal/ext/transcribe/config.go`
- Test: `sidecar/internal/ext/ext_test.go`, `sidecar/internal/ext/transcribe/config_test.go`

**Interfaces:**
- Produces:
  - `ext.Settings interface{ GetSetting(ctx, key string) (string, bool, error); SetSetting(ctx, key, value string) error }` (satisfied by `*store.DB`).
  - `ext.Info{ID, Enabled, Version}` with JSON keys `id`, `enabled`, `version`; `func ext.List(ctx, s Settings) []Info` — built-ins only: `[{ID:"transcribe", Version:"1"}]`.
  - `transcribe.Config`:
    ```go
    type Config struct {
        Enabled        bool     `json:"enabled"`          // default false
        Projects       []string `json:"projects"`         // empty = all projects
        Language       string   `json:"language"`         // "auto" (default) or ^[a-z]{2,3}$
        MaxSeconds     int      `json:"max_seconds"`      // 10..3600, default 600
        Model          string   `json:"model"`            // catalog id or "custom"; default Recommend(RAMBytes())
        ModelPath      string   `json:"model_path"`       // only for "custom"
        WhisperPath    string   `json:"whisper_path"`     // "" = auto
        FFmpegPath     string   `json:"ffmpeg_path"`      // "" = auto
        Concurrency    int      `json:"concurrency"`      // 1..4, default 1
        Video          bool     `json:"video"`            // default true
        Keyframes      bool     `json:"keyframes"`        // default false
        KeyframeEveryS int      `json:"keyframe_every_s"` // 5..120, default 10
    }
    ```
    Stored as JSON under setting key `ext_transcribe`.
  - `func Load(ctx, s ext.Settings) Config` — unreadable/invalid JSON → `Default()` with `Enabled=false` (fail closed).
  - `func (c Config) Validate() error` — returns the first problem as `field: reason` (e.g. `max_seconds: must be 10..3600`).
  - `func Save(ctx, s ext.Settings, c Config) error` — validates first.
  - `func (c Config) Applies(projectIDs []string) bool` — Enabled and (Projects empty or intersection non-empty).

- [ ] **Step 1: Write the failing tests**

```go
func TestConfig_DefaultsOff(t *testing.T)            // Load on empty settings → Enabled false, Language "auto", MaxSeconds 600, Concurrency 1, Video true, Keyframes false, KeyframeEveryS 10
func TestConfig_CorruptJSONFailsClosed(t *testing.T) // setting "{" → Enabled false
func TestConfig_Validate(t *testing.T)               // table: language "english" ✗, "tr" ✓; max_seconds 5 ✗; concurrency 5 ✗; model "huge" ✗; model "custom" with ModelPath "" ✗; whisper_path "relative" ✗
func TestConfig_Applies(t *testing.T)                // Projects nil + ["p1"] → true; Projects ["p2"] + ["p1"] → false; Enabled false → false
func TestExtList_ReflectsEnabled(t *testing.T)
```

- [ ] **Step 2: Run, fail** — `cd sidecar && go test ./internal/ext/... -run 'Config|ExtList' -count=1` → FAIL.
- [ ] **Step 3: Implement.** Paths are validated for form only here (absolute); existence/executability is checked by the control API on PUT (Task 8).
- [ ] **Step 4: Run, pass** — same command → PASS.
- [ ] **Step 5: Commit**

```bash
git add sidecar/internal/ext
git commit -m "feat(sidecar): extension registry and transcription config"
```

---

### Task 6: Job manager and pipeline hook

**Files:**
- Create: `sidecar/internal/ext/transcribe/manager.go`
- Modify: `sidecar/internal/wa/pipeline.go`, `sidecar/internal/wa/normalize_media.go`
- Test: `sidecar/internal/ext/transcribe/manager_test.go`, `sidecar/internal/wa/pipeline_test.go` (add cases)

**Interfaces:**
- Consumes: Tasks 1–5.
- Produces (wa):
  - `type Enricher interface { Accept(ctx context.Context, ev model.Event, projects []string, live bool) (proc *model.Processing, start func()) }`
  - `Pipeline.Ext Enricher` (nil = 0.0.1 behaviour). In `Ingest`, after a successful `SaveMessage`: `if p.Ext != nil { proc, start = p.Ext.Accept(ctx, ev, projects, live) }`; set `ev.Processing = proc` on the published copy only (never saved); `Publish`; then `if start != nil { start() }`. `IngestHistory` passes `live=false`; `Ingest`/`ReleaseHeld` pass `live=true` (split into an unexported `ingest(ctx, ev, raw, live)`).
  - `func MediaSeconds(kind string, raw []byte) (int, bool)` — `AudioMessage.GetSeconds()` / `VideoMessage.GetSeconds()`.
- Produces (transcribe):
  ```go
  type Deps struct {
      Store     *store.DB
      Gate      interface{ Canonical(context.Context, types.JID) (types.JID, bool); Projects(context.Context, types.JID) []string }
      Hub       interface{ Publish(model.Event, []string) }
      Media     interface{ DownloadMedia(ctx context.Context, ev model.Event, mediaDir string) (string, error) }
      MediaDir, Home string
      Seconds   func(kind string, raw []byte) (int, bool)
      Engine    func(Config) (*Engine, error) // builds from discovery + model; error → tool_missing / model_missing
      OnJobs    func(running, queued int)     // tray/SSE
      Log       zerolog.Logger
  }
  func NewManager(d Deps) *Manager
  func (m *Manager) Start(ctx context.Context)           // removes <home>/tmp/tx-*, requeues PendingTranscripts, starts Concurrency workers
  func (m *Manager) Accept(ctx, ev, projects, live) (*model.Processing, func())
  func (m *Manager) Enqueue(ctx context.Context, chat, id string) error // used by the transcribe tool; ErrDisabled, ErrBusy (queue full)
  func (m *Manager) Reconfigure(c Config)                // new concurrency; disabled → cancel queued (status cancelled, no monitor event) and running jobs
  func (m *Manager) Jobs() (running, queued int)
  func (m *Manager) Enabled(projectIDs []string) bool  // Load(...).Applies(projectIDs); satisfies mcpserver Transcriber
  const ProcessingNote = "Automatic transcription in progress, please wait for the transcript event."
  ```
- Accept rules (all must hold, else `nil, nil`): config `Applies(projects)`; `live`; `ev.Type` is `audio` (Media.Kind `audio` or `voice`) or `video` with `Config.Video`; not `Revoked`; `Seconds` unknown or `≤ MaxSeconds` (known and over → store `failed/too_long` silently, no pending event); `PutTranscriptPending` created. Queue capacity 100; full → `failed/busy`, no pending note.
- Worker: reload message with `Store.MessageByID`-equivalent by `(chat,id)`; revoked/missing → `DeleteTranscript`, stop. Download if `Media.Path == ""`. Run engine with `KeyframeDir = <MediaDir>/<sanitized chat>/<sanitized id>.kf` (0700). `FinishTranscript`. Recompute `projects := Gate.Projects(chat)`; empty → `DeleteTranscript`, no publish. Publish `model.Event{ID, Chat, ChatName, Sender, SenderName, FromMe, TS: now, Type: "transcript"|"transcript_failed", Transcript: &t}`. Audit `Entry{Actor:"extension:transcribe", Action:"transcribe.run", Target: chat, Result: ok|error, Detail: "message=<id>; kind=<kind>; model=<id>; duration_s=<n>; ms=<n>[; reason=<code>]"}` — never transcript text.

- [ ] **Step 1: Write the failing tests** (real `store.DB` in a temp dir, fake gate/hub/media, fake tools from Task 2)

```go
func TestPipeline_ExtNilIsUnchanged(t *testing.T)            // Ext nil → published event has Processing nil (existing behaviour)
func TestPipeline_ProcessingOnlyOnPublishedCopy(t *testing.T) // Ext returns proc → hub sees Processing, stored row has no processing; start() called after Publish
func TestPipeline_HistoryNotLive(t *testing.T)               // IngestHistory → Accept called with live=false
func TestPipeline_DroppedChatNeverReachesExt(t *testing.T)   // not-allowed chat → Accept never called
func TestManager_VoiceEndToEnd(t *testing.T)                 // voice event → pending event (Note == ProcessingNote) then "transcript" event same ID/Chat, Text "Merhaba dünya"; audit transcribe.run ok
func TestManager_OffByDefault(t *testing.T)                  // default config → Accept returns nil,nil; no transcripts row
func TestManager_ProjectNotSelected(t *testing.T)            // Projects ["p2"], message in p1 → nil
func TestManager_ToolMissingFails(t *testing.T)              // Engine returns tool_missing → "transcript_failed" event, Transcript.Error "tool_missing", audit result error, original message still in History
func TestManager_RevokedBeforeRunSkips(t *testing.T)         // revoke saved before worker runs → no transcript event, row gone
func TestManager_MembershipLostDropsResult(t *testing.T)     // gate.Projects returns [] at publish → no publish, row deleted
func TestManager_RequeuesPendingOnStart(t *testing.T)        // pending row exists before Start → exactly one transcript event
func TestManager_DisableCancelsQueued(t *testing.T)          // concurrency 1, 3 queued, Reconfigure(disabled) → remaining rows "cancelled", no extra monitor events
func TestManager_DuplicateAcceptIgnored(t *testing.T)        // same (chat,id) twice (re-delivery) → one job
func TestManager_JobsCounterCallsOnJobs(t *testing.T)
```

- [ ] **Step 2: Run, fail** — `cd sidecar && go test ./internal/wa/ ./internal/ext/transcribe/ -run 'Pipeline_|Manager_' -count=1` → FAIL.
- [ ] **Step 3: Implement** pipeline hook, `MediaSeconds`, manager (buffered channel queue + per-job `context.WithCancel` kept in a map for `Reconfigure`).
- [ ] **Step 4: Run, pass** — `cd sidecar && go test -race ./internal/... -count=1` → PASS.
- [ ] **Step 5: Commit**

```bash
git add sidecar/internal/wa sidecar/internal/ext/transcribe
git commit -m "feat(sidecar): transcription job manager hooked after the gate"
```

---

### Task 7: MCP tools

**Files:**
- Modify: `sidecar/internal/mcpserver/server.go` (Deps), `sidecar/internal/mcpserver/tools.go`
- Test: `sidecar/internal/mcpserver/transcribe_test.go`

**Interfaces:**
- Consumes: `store.Transcript`, `Manager.Enqueue`, `transcribe.Load`.
- Produces:
  - `mcpserver.Deps.Transcriber interface{ Enqueue(ctx context.Context, chat, id string) error; Enabled(projectIDs []string) bool }` (nil = extension unavailable).
  - Tool `get_transcript` (read-only): in `messageIn` → out `{chat, message_id, status: "done"|"failed"|"pending"|"none", transcript *model.Transcript}`. Example `{"message_id":"3EB0…"}`.
  - Tool `transcribe` (not read-only; does not need `CanWrite` — it does not send anything): in `messageIn` → out `{chat, message_id, status:"queued"}`; errors: `transcription is off for this chat` (denied), `message has no audio or video`, `transcription queue is full, try later`; per-agent limit **10 per hour** (in-memory sliding window in mcpserver; error `rate limited: transcribe allows 10 per hour`). Re-transcribing a `done` message is allowed (`SetTranscriptPending`) and goes through the monitor like a live one but with no pending note.
  - `get_media` gains `keyframe int` (`json:"keyframe,omitempty"`, 1-based): serves `<keyframe_dir>/NN.jpg` after the usual message/chat checks and `insideDir(MediaDir, path)`; inline like images.
  - `helloOut.Extensions []string` (`json:"extensions,omitempty"`): `["transcribe"]` when enabled for any of the agent's projects; omitted otherwise (keeps 0.0.1 shape when off).
  - Tool descriptions (exact text):
    - get_transcript: `Read the stored transcript of a voice, audio or video message (Pigeonhole transcription extension). Video transcripts have timed segments with a language per segment.`
    - transcribe: `Queue transcription of an older voice, audio or video message. The result arrives on your monitor as a transcript event. Max 10 per hour.`
- `get_history` needs no code change (store attaches transcripts, Task 1).

- [ ] **Step 1: Write the failing tests** (extend `newEnv` with a fake Transcriber)

```go
func TestMCP_GetTranscriptDone(t *testing.T)          // stored done transcript → status "done", Text present; audit get_transcript ok with no text in Detail
func TestMCP_GetTranscriptOtherProjectNotFound(t *testing.T) // message in a chat outside agent's projects → "message not found"
func TestMCP_TranscribeOffDenied(t *testing.T)        // Enabled false → error "transcription is off for this chat", audit denied
func TestMCP_TranscribeRateLimit(t *testing.T)        // 11th call within an hour (fake clock) → rate limited
func TestMCP_TranscribeNoMedia(t *testing.T)
func TestMCP_GetMediaKeyframe(t *testing.T)           // keyframe 2 → ImageContent jpeg; keyframe 99 → "media unavailable"
func TestMCP_HelloExtensionsOmittedWhenOff(t *testing.T) // raw JSON of hello has no "extensions" key
func TestMCP_HistoryCarriesTranscript(t *testing.T)
```

- [ ] **Step 2: Run, fail** — `cd sidecar && go test ./internal/mcpserver/ -run 'Transcri|Keyframe|HelloExtensions|HistoryCarries' -count=1` → FAIL.
- [ ] **Step 3: Implement**, registering both tools in `registerTools` after `get_media` using the existing `add(...)`/`tool(...)` pattern.
- [ ] **Step 4: Run, pass** — `cd sidecar && go test -race ./internal/mcpserver/ -count=1` → PASS.
- [ ] **Step 5: Commit**

```bash
git add sidecar/internal/mcpserver
git commit -m "feat(sidecar): get_transcript and transcribe MCP tools, keyframes via get_media"
```

---

### Task 8: Control API and app wiring

**Files:**
- Create: `sidecar/internal/control/extensions.go`
- Modify: `sidecar/internal/control/api.go` (routes, Deps), `sidecar/internal/app/app.go`
- Test: `sidecar/internal/control/extensions_test.go`, `sidecar/internal/app/app_test.go` (one wiring case)

**Interfaces:**
- Consumes: Tasks 2–7.
- Produces (`control.Deps.Transcribe *TranscribeDeps`, nil = routes return 404):
  - `GET /api/extensions` → `[]ext.Info`.
  - `GET /api/extensions/transcribe` → `{config: Config, discovery: Discovery, models: [{id, size, speed, quality, present, recommended}], ram_bytes, jobs: {running, queued}, download: {id, done, total, status} | null}`.
  - `PUT /api/extensions/transcribe` body: partial `Config` (merge onto current) → validated; `whisper_path`/`ffmpeg_path` (when non-empty) pass `ValidateBinary` and the discovery probe; `model_path` passes `CheckCustomModel`; turning `enabled` on requires whisper, ffmpeg and the selected model present, else **409** `{"error":"setup_incomplete","missing":["whisper","ffmpeg","model"]}`. On success: `Save`, `Manager.Reconfigure`, audit `extension.update` (`Detail` lists changed keys and values; paths included, never anything else), SSE `extensions` with the new GET body.
  - `POST /api/extensions/transcribe/models/{id}/download` → 202, starts `Downloader` in the background (one at a time: 409 `download_running`); SSE `model_download` `{id, done, total, status:"running"|"done"|"failed"|"cancelled", error}` at most every 250 ms; audit `extension.model_download` ok/error with `model=<id>`.
  - `DELETE /api/extensions/transcribe/models/{id}/download` → cancels.
  - `POST /api/extensions/transcribe/test` → runs `say -o <tmp>/sample.aiff "Pigeonhole transcription test"` then `Engine.Transcribe` (audio, language auto) with a 3-minute timeout → `{ok, text, languages, ms}` or `{ok:false, error}`; audit `extension.test`. `say` path is `TranscribeDeps.Say` (default `/usr/bin/say`).
  - SSE `jobs` `{running, queued}` from `Manager.OnJobs` (coalesced, ≤ 4/s).
- app.go: build `Manager` with `Engine` factory (Discover + model path), set `pipe.Ext = mgr` only via the interface, `mgr.Start(ctx)` after the client pipeline is set and before `client.Start`, pass `Transcriber` to mcpserver and `Transcribe` to control. `<home>/models` and `<home>/tmp` created 0700 by `Start`.

- [ ] **Step 1: Write the failing tests**

```go
func TestExt_ListDefaultsOff(t *testing.T)               // GET /api/extensions → [{"id":"transcribe","enabled":false,…}]
func TestExt_PutValidation400(t *testing.T)              // {"max_seconds":5} → 400 "max_seconds: must be 10..3600"; nothing saved
func TestExt_EnableWithoutSetup409(t *testing.T)         // tools missing → 409 setup_incomplete, missing lists exact items
func TestExt_EnableWithFakesOK(t *testing.T)             // fake whisper/ffmpeg paths + present test model → 200, audit extension.update, SSE "extensions"
func TestExt_PutRejectsNonExecPath(t *testing.T)
func TestExt_DownloadProgressAndSingleFlight(t *testing.T) // httptest model server; second POST → 409; SSE model_download reaches status "done"
func TestExt_TestSampleWithFakes(t *testing.T)           // fake-say + fakes → {ok:true, text:"Merhaba dünya"}
func TestExt_RequiresControlToken(t *testing.T)          // no X-Control-Token → 401 (existing auth middleware)
func TestApp_ExtensionOffKeepsPipelineBehaviour(t *testing.T) // app_test: serve with default settings, MCP hello has no "extensions"
```

- [ ] **Step 2: Run, fail** — `cd sidecar && go test ./internal/control/ ./internal/app/ -run 'Ext_|ExtensionOff' -count=1` → FAIL.
- [ ] **Step 3: Implement** handlers in `extensions.go`; register routes in `routes()`.
- [ ] **Step 4: Run, pass** — `cd sidecar && go vet ./... && go test -race -count=1 ./...` → PASS.
- [ ] **Step 5: Commit**

```bash
git add sidecar/internal/control sidecar/internal/app
git commit -m "feat(sidecar): extensions control API, model download and self-test"
```

---

### Task 9: Extensions page (UI) with file chooser and Homebrew link

**Files:**
- Modify: `app/src/api.ts`, `app/src/App.tsx`, `app/src/i18n/locales/en.json`, `tr.json`
- Create: `app/src/pages/Extensions.tsx`, `app/src/pages/Extensions.logic.ts`, `app/src/pages/Extensions.logic.test.ts`
- Modify: `app/package.json`, `app/src-tauri/Cargo.toml`, `app/src-tauri/src/lib.rs`, `app/src-tauri/capabilities/default.json`

**Interfaces:**
- Consumes: Task 8 endpoints and SSE events `extensions`, `model_download`, `jobs`.
- Produces:
  - `api.ts`: types `ExtInfo`, `TranscribeConfig`, `Discovery`, `ModelRow`, `TranscribeState`, `DownloadState`; calls `extensions()`, `transcribe()`, `putTranscribe(p: Partial<TranscribeConfig>)`, `downloadModel(id)`, `cancelDownload(id)`, `testTranscribe()`.
  - `Extensions.logic.ts`: `checklist(s: TranscribeState): {whisper: boolean; ffmpeg: boolean; model: boolean; ready: boolean}`; `formatBytes(n: number): string`; `modelLabelKey(m: ModelRow): string` (`extensions.transcribe.model.recommended` when `recommended`); `missingFromError(e: unknown): string[]` (reads 409 `missing`).
  - Page `extensions` in `NAV` after `settings` (icon `Puzzle` from lucide-react), `nav.extensions`, `pageHint.extensions`. Decision: a top-level page rather than a sub-tab of Settings, because Settings is a flat form; the page title reads "Extensions" and the nav item sits directly under Settings.
- Page layout: list of extensions (one row: name, one-line description, `Switch`); selecting the row shows the detail: (1) checklist (whisper-cli, ffmpeg, model) with detected path/version and a "Choose…" button per tool (`@tauri-apps/plugin-dialog` `open({ multiple: false, directory: false })`, result sent via `putTranscribe`); (2) when something is missing: the install command in a code box with a Copy button (clipboard plugin) and, if `discovery.brew === false`, an "Open brew.sh" button (`@tauri-apps/plugin-opener` `openUrl("https://brew.sh")`); "Check again" refetches; (3) model picker (Selector) with size/speed/quality + "Recommended for this Mac" badge, Download button with a progress bar (from SSE), Cancel, and "Use a model file…" (dialog → `{model:"custom", model_path}`); (4) settings: projects (all / selected multi-select from `api.projects()`), language (`auto`, `en`, `tr`, `de`, `fr`, `es`, `ar`, `ru` + free text 2–3 letters), max duration, concurrency, video review on/off, keyframes on/off + interval; (5) "Test with a sample" button showing the returned text. The enable switch is disabled with a hint until `checklist().ready`; a 409 shows the missing items.
- Tauri: add `tauri-plugin-dialog = "2"` and `tauri-plugin-opener = "2"`; init in `lib.rs`; capabilities add `dialog:allow-open` and an opener permission scoped to `https://brew.sh` only (`{"identifier":"opener:allow-open-url","allow":[{"url":"https://brew.sh"}]}`). Update the capabilities `description` string accordingly.

- [ ] **Step 1: Write the failing tests**

```ts
describe("extensions logic", () => {
  it("checklist is ready only when all three are present", () => { /* whisper.found, ffmpeg.found, model present → ready true; any false → ready false */ });
  it("formats sizes", () => { expect(formatBytes(147951465)).toBe("148 MB"); expect(formatBytes(1624555275)).toBe("1.6 GB"); });
  it("reads missing items from a 409", () => { expect(missingFromError({ status: 409, body: { error: "setup_incomplete", missing: ["whisper","model"] } })).toEqual(["whisper","model"]); });
});
```

- [ ] **Step 2: Run, fail** — `cd app && pnpm vitest run src/pages/Extensions.logic.test.ts` → FAIL.
- [ ] **Step 3: Implement** logic, api calls, page, nav, i18n (en + tr for every string), Tauri plugins.
- [ ] **Step 4: Verify**

Run: `cd app && pnpm vitest run && pnpm build && cd src-tauri && cargo fmt --check && cargo clippy --all-targets -- -D warnings && cargo test`
Expected: all PASS (i18n parity test included).
Manual (`pnpm tauri dev` with the sidecar): page renders, "Choose…" opens the native panel, brew.sh opens in the default browser, nothing else is openable.

- [ ] **Step 5: Commit**

```bash
git add app
git commit -m "feat(app): Extensions page for voice and video transcription"
```

---

### Task 10: Activity badge and tray line

**Files:**
- Modify: `app/src/pages/Audit.actions.ts`, `app/src/pages/Audit.tsx`, `app/src/tray/TrayPanel.tsx`, `app/src/tray/quota.ts` (or a new `app/src/tray/jobs.ts`), `app/src/i18n/locales/{en,tr}.json`
- Test: `app/src/tray/jobs.test.ts`, existing `app/src/i18n/i18n.test.ts`

**Interfaces:**
- Consumes: audit actions from Tasks 6–8 (`transcribe.run`, `get_transcript`, `transcribe`, `extension.update`, `extension.model_download`, `extension.test`), SSE `jobs`.
- Produces:
  - `ACTIONS` extended with those six strings (+ `audit.actions.*` i18n keys in both locales).
  - `isTranscriptAction(action: string): boolean` in `Audit.actions.ts` (`transcribe.run`, `get_transcript`, `transcribe`) → Audit row shows a small `Badge label={t("audit.transcriptBadge")} variant="info"`.
  - `jobsLine(j: {running: number; queued: number}, t: TFunction): string | null` in `app/src/tray/jobs.ts` — `null` when both 0; else `tray.transcribing` with `count = running + queued` (plural keys `tray.transcribing_one` / `_other`): en "Transcribing {{count}} voice message…" / "Transcribing {{count}} messages…", tr "{{count}} sesli mesaj yazıya dökülüyor…" / "{{count}} mesaj yazıya dökülüyor…".
  - TrayPanel subscribes to `jobs` via existing `subscribe`/`payload` and renders the line under the status block.

- [ ] **Step 1: Write the failing tests**

```ts
it("no line when idle", () => expect(jobsLine({ running: 0, queued: 0 }, t)).toBeNull());
it("counts running and queued", () => expect(jobsLine({ running: 1, queued: 0 }, t)).toBe("Transcribing 1 voice message…"));
it("transcript actions get a badge", () => { expect(isTranscriptAction("transcribe.run")).toBe(true); expect(isTranscriptAction("send_message")).toBe(false); });
```

- [ ] **Step 2: Run, fail** — `cd app && pnpm vitest run src/tray/jobs.test.ts` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run, pass** — `cd app && pnpm vitest run && pnpm build` → PASS.
- [ ] **Step 5: Commit**

```bash
git add app/src
git commit -m "feat(app): transcript badge in Activity and tray progress line"
```

---

### Task 11: Docs and version 0.0.2

**Files:**
- Modify: `README.md`, `CHANGELOG.md`
- Modify (version): `app/package.json`, `app/src-tauri/Cargo.toml`, `app/src-tauri/Cargo.lock` (via `cargo update -p <crate name> --offline` or `cargo check`), `app/src-tauri/tauri.conf.json`, `sidecar/cmd/pigeonholed/main.go` (`var version`), `sidecar/internal/mcpserver/server.go` (`serverVersion`), `.github/ISSUE_TEMPLATE/bug_report.yml` (placeholder), and any test asserting `0.0.1` (`grep -rn '"0\.0\.1"' sidecar app/src app/src-tauri/src`).

- [ ] **Step 1: Docs.** README: a short "Extensions" section (what transcription does, that it is off by default and local-only, `brew install whisper-cpp ffmpeg`, the model list, the MCP additions `get_transcript`, `transcribe`, `processing` / `transcript` / `transcript_failed` events, `get_media` `keyframe`). Update the README version badge/notice to 0.0.2 pre-release. CHANGELOG: read `docs/RELEASING.md` and `.github/workflows/release.yml` first for any changelog parsing; then add the 0.0.2 entries (Added: extension system, voice transcription, video review, Extensions page, tray line, MCP tools/events) in the format those files expect, keeping the 0.0.1 notes intact.
- [ ] **Step 2: Bump every version string listed above from 0.0.1 to 0.0.2.**
- [ ] **Step 3: Verify**

Run: `grep -rn '0\.0\.1' --exclude-dir=node_modules --exclude-dir=target --exclude-dir=.git . | grep -v '127\.0\.0\.1' | grep -v CHANGELOG`
Expected: no hits other than historical notes in `docs/superpowers/`.
Run: `cd sidecar && go vet ./... && go test -race -count=1 ./... && cd ../app && pnpm vitest run && pnpm build && cd src-tauri && cargo test`
Expected: PASS.

- [ ] **Step 4: Commit (no tag, no release, no push of tags)**

```bash
git add README.md CHANGELOG.md app sidecar .github
git commit -m "chore: version 0.0.2"
```

---

## Decisions made for the owner (reasonable calls, flagged)

1. **History-sync messages are not transcribed automatically** (only live arrivals); agents can ask with `transcribe(message_id)`. Prevents a CPU storm after pairing.
2. **Self-test uses macOS `say`** to generate the sample, so no audio file ships in the app.
3. **Extensions is its own nav page** directly under Settings, not a sub-tab.
4. **Tool registration is static:** `get_transcript`/`transcribe` always exist and answer "off for this chat" when disabled; event and history shapes are unchanged when off.
5. **Model recommendation by RAM:** < 8 GB base, < 16 GB small, otherwise large-v3-turbo.
6. **`transcribe` tool:** 10 per agent per hour, no write permission needed (it sends nothing to WhatsApp).
7. **Two new Tauri plugins:** `dialog` (open-file only) and `opener` (scoped to `https://brew.sh` only).
8. **Migration number** is "next free" because the auth change may take 003 first.
