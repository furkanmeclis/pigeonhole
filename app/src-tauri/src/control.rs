//! Control API client (http://127.0.0.1:<control_port>/api, `X-Control-Token`, no Origin
//! header) and the `/api/events` SSE consumer that keeps the tray model live (state, kill
//! switch, language). The popover panel reads everything else from the sidecar itself.

use std::sync::Arc;
use std::time::Duration;

use futures_util::StreamExt;
use serde::Deserialize;

use crate::i18n::Lang;
use crate::sidecar::{Backoff, Ports, Shared};

/// Audit entry as sent in the SSE `audit` event (the tray only watches kill_switch).
#[derive(Debug, Clone, Deserialize, PartialEq)]
pub struct AuditEntry {
    #[serde(default)]
    pub action: String,
    #[serde(default)]
    pub result: String,
    #[serde(default)]
    pub detail: String,
}

#[derive(Debug, Deserialize)]
pub struct Status {
    pub state: String,
    #[serde(default)]
    pub monitors: u32,
    #[serde(default)]
    pub kill: bool,
}

/// The part of GET /api/settings (and the SSE `settings` event) the tray uses.
#[derive(Debug, Deserialize)]
pub struct UiSettings {
    #[serde(default)]
    pub ui_locale: String,
    /// The owner opted in to system notifications (off by default).
    #[serde(default)]
    pub system_notifications: bool,
}

#[derive(Deserialize)]
struct StateEvent {
    state: String,
}

#[derive(Deserialize)]
struct MonitorsEvent {
    count: u32,
}

/// One pending agent connection (SSE `connect_requests`). `client_name` is reported by the
/// client: untrusted, only ever shown as plain text.
#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct PendingRequest {
    pub id: String,
    #[serde(default)]
    pub client_name: String,
    #[serde(default)]
    pub code: String,
}

/// A keyword alert to announce (SSE `keyword_alert`): the chat's name and the keyword. The
/// sidecar never puts message text in it and throttles it per chat.
#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct KeywordAlert {
    #[serde(default)]
    pub chat: String,
    #[serde(default)]
    pub keyword: String,
}

/// The end-of-day summary (SSE `daily_report`): counts only, never message content.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct DailyReport {
    #[serde(default)]
    pub agents: u64,
    #[serde(default)]
    pub read: u64,
    #[serde(default)]
    pub sent: u64,
    #[serde(default)]
    pub alerts: u64,
}

/// Alerts waiting to be posted; more are dropped until the tray renderer catches up.
pub const MAX_PENDING_ALERTS: usize = 8;

#[derive(Deserialize)]
struct ConnectRequestsEvent {
    requests: Vec<PendingRequest>,
}

/// Heartbeats arrive every 15 s; a silent stream for this long is treated as dead.
const STREAM_IDLE: Duration = Duration::from_secs(45);
const REQUEST_TIMEOUT: Duration = Duration::from_secs(10);

fn url(p: Ports, path: &str) -> String {
    format!("http://127.0.0.1:{}{}", p.control_port, path)
}

pub async fn get_status(s: &Shared, p: Ports) -> Result<Status, String> {
    s.http
        .get(url(p, "/api/status"))
        .header("X-Control-Token", s.token())
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
        .and_then(|r| r.error_for_status())
        .map_err(|e| e.without_url().to_string())?
        .json()
        .await
        .map_err(|e| e.to_string())
}

pub async fn get_settings(s: &Shared, p: Ports) -> Result<UiSettings, String> {
    s.http
        .get(url(p, "/api/settings"))
        .header("X-Control-Token", s.token())
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
        .and_then(|r| r.error_for_status())
        .map_err(|e| e.without_url().to_string())?
        .json()
        .await
        .map_err(|e| e.to_string())
}

pub async fn set_kill(s: &Shared, on: bool) -> Result<(), String> {
    let p = s.ports().ok_or("sidecar not ready")?;
    s.http
        .post(url(p, "/api/kill"))
        .header("X-Control-Token", s.token())
        .json(&serde_json::json!({ "on": on }))
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
        .and_then(|r| r.error_for_status())
        .map_err(|e| e.without_url().to_string())?;
    Ok(())
}

/// Asks the sidecar to stop gracefully (Windows has no SIGTERM; see sidecar::shutdown).
#[cfg(windows)]
pub async fn request_shutdown(s: &Shared, p: Ports) -> Result<(), String> {
    s.http
        .post(url(p, "/api/shutdown"))
        .header("X-Control-Token", s.token())
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
        .and_then(|r| r.error_for_status())
        .map_err(|e| e.without_url().to_string())?;
    Ok(())
}

// ---------------------------------------------------------------------------
// SSE parsing

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SseEvent {
    pub event: String,
    pub data: String,
}

/// Incremental text/event-stream parser (event + data fields; comments ignored).
#[derive(Default)]
pub struct SseParser {
    buf: Vec<u8>,
    event: String,
    data: Vec<String>,
}

impl SseParser {
    pub fn push(&mut self, chunk: &[u8]) -> Vec<SseEvent> {
        self.buf.extend_from_slice(chunk);
        let mut out = Vec::new();
        while let Some(i) = self.buf.iter().position(|&b| b == b'\n') {
            let raw: Vec<u8> = self.buf.drain(..=i).collect();
            let line = String::from_utf8_lossy(&raw);
            let line = line.trim_end_matches(['\n', '\r']);
            if line.is_empty() {
                if !self.data.is_empty() {
                    let event = if self.event.is_empty() {
                        "message".to_string()
                    } else {
                        std::mem::take(&mut self.event)
                    };
                    out.push(SseEvent {
                        event,
                        data: self.data.join("\n"),
                    });
                }
                self.event.clear();
                self.data.clear();
                continue;
            }
            if line.starts_with(':') {
                continue; // comment / heartbeat
            }
            let (field, value) = match line.split_once(':') {
                Some((f, v)) => (f, v.strip_prefix(' ').unwrap_or(v)),
                None => (line, ""),
            };
            match field {
                "event" => self.event = value.to_string(),
                "data" => self.data.push(value.to_string()),
                _ => {}
            }
        }
        out
    }
}

// ---------------------------------------------------------------------------
// event loop

/// Keeps the tray model in sync with the sidecar: waits for ports, fills from
/// /api/status and /api/settings, then follows /api/events; reconnects with backoff and restarts
/// whenever the sidecar (ports) changes.
pub fn start_events(shared: Arc<Shared>) {
    tauri::async_runtime::spawn(async move {
        let mut ports_rx = shared.subscribe_ports();
        let mut backoff = Backoff::new(1, 30);
        loop {
            let current = *ports_rx.borrow_and_update();
            let Some(p) = current else {
                if ports_rx.changed().await.is_err() {
                    return;
                }
                continue;
            };
            tokio::select! {
                r = follow(&shared, p, &mut backoff) => {
                    if let Err(e) = r {
                        log::warn!("control events: {e}");
                    }
                    // Without the stream the pending list cannot be kept current; drop it
                    // rather than show a stale attention dot (the reconnect sends it again).
                    shared.update_tray(|m| m.pending.clear());
                    let d = backoff.next_delay();
                    tokio::select! {
                        _ = tokio::time::sleep(d) => {}
                        r = ports_rx.changed() => if r.is_err() { return },
                    }
                }
                r = ports_rx.changed() => if r.is_err() { return },
            }
        }
    });
}

async fn follow(s: &Shared, p: Ports, backoff: &mut Backoff) -> Result<(), String> {
    let req = s
        .http
        .get(url(p, "/api/events"))
        .header("X-Control-Token", s.token())
        .header("Accept", "text/event-stream")
        .send();
    // The body streams forever, so only the response headers get a deadline.
    let resp = tokio::time::timeout(REQUEST_TIMEOUT, req)
        .await
        .map_err(|_| "event stream: no response headers in time".to_string())?
        .and_then(|r| r.error_for_status())
        .map_err(|e| e.without_url().to_string())?;

    // Initial fill after subscribing so nothing between fill and stream is lost.
    let st = get_status(s, p).await?;
    let ui = get_settings(s, p).await?;
    let lang = Lang::from_setting(&ui.ui_locale);
    s.update_tray(|m| {
        m.lang = lang;
        m.notifications = ui.system_notifications;
        m.state = st.state;
        m.monitors = st.monitors;
        m.kill = st.kill;
        // The sidecar sends the pending list right after subscribing; until then, none.
        m.pending.clear();
    });
    backoff.reset();
    log::info!("control events connected");

    let mut stream = resp.bytes_stream();
    let mut parser = SseParser::default();
    loop {
        let chunk = match tokio::time::timeout(STREAM_IDLE, stream.next()).await {
            Err(_) => return Err("event stream idle; reconnecting".into()),
            Ok(None) => return Err("event stream closed".into()),
            Ok(Some(Err(e))) => return Err(e.without_url().to_string()),
            Ok(Some(Ok(c))) => c,
        };
        let events = parser.push(&chunk);
        if events.is_empty() {
            continue;
        }
        s.update_tray(|m| {
            for ev in &events {
                apply(m, ev);
            }
        });
    }
}

fn apply(m: &mut crate::tray::TrayModel, ev: &SseEvent) {
    match ev.event.as_str() {
        "state" => {
            if let Ok(v) = serde_json::from_str::<StateEvent>(&ev.data) {
                m.state = v.state;
            }
        }
        "monitors" => {
            if let Ok(v) = serde_json::from_str::<MonitorsEvent>(&ev.data) {
                m.monitors = v.count;
            }
        }
        "settings" => {
            if let Ok(v) = serde_json::from_str::<UiSettings>(&ev.data) {
                m.lang = Lang::from_setting(&v.ui_locale);
                m.notifications = v.system_notifications;
            }
        }
        "connect_requests" => {
            if let Ok(v) = serde_json::from_str::<ConnectRequestsEvent>(&ev.data) {
                m.pending = v.requests;
            }
        }
        "keyword_alert" => {
            if let Ok(a) = serde_json::from_str::<KeywordAlert>(&ev.data) {
                if m.alerts.len() < MAX_PENDING_ALERTS {
                    m.alerts.push(a);
                }
            }
        }
        "daily_report" => {
            if let Ok(r) = serde_json::from_str::<DailyReport>(&ev.data) {
                m.daily = Some(r);
            }
        }
        "audit" => {
            if let Ok(e) = serde_json::from_str::<AuditEntry>(&ev.data) {
                if e.action == "kill_switch" && e.result == "ok" {
                    m.kill = e.detail == "on";
                }
            }
        }
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sse_parser_events_and_heartbeat() {
        let mut p = SseParser::default();
        let mut got =
            p.push(b"event: state\ndata: {\"state\":\"connected\"}\n\n: heartbeat\n\nevent: moni");
        got.extend(p.push(b"tors\r\ndata: {\"count\":2}\r\n\r\n"));
        assert_eq!(
            got,
            vec![
                SseEvent {
                    event: "state".into(),
                    data: "{\"state\":\"connected\"}".into()
                },
                SseEvent {
                    event: "monitors".into(),
                    data: "{\"count\":2}".into()
                },
            ]
        );
    }

    #[test]
    fn apply_updates_model() {
        let mut m = crate::tray::TrayModel::default();
        apply(
            &mut m,
            &SseEvent {
                event: "state".into(),
                data: "{\"state\":\"waiting_qr\"}".into(),
            },
        );
        apply(
            &mut m,
            &SseEvent {
                event: "monitors".into(),
                data: "{\"count\":3}".into(),
            },
        );
        let a = r#"{"id":1,"ts":"2026-12-22T10:00:00Z","actor":"user","action":"kill_switch","target":"","result":"ok","detail":"on"}"#;
        apply(
            &mut m,
            &SseEvent {
                event: "audit".into(),
                data: a.into(),
            },
        );
        assert_eq!(m.state, "waiting_qr");
        assert_eq!(m.monitors, 3);
        assert!(m.kill);
        for _ in 0..20 {
            apply(
                &mut m,
                &SseEvent {
                    event: "audit".into(),
                    data: a.replace("\"on\"", "\"off\""),
                },
            );
        }
        assert!(!m.kill);
        // A failed kill_switch attempt must not change the state.
        let failed = r#"{"id":2,"ts":"2026-12-22T10:00:00Z","actor":"user","action":"kill_switch","target":"","result":"error","detail":"on (not persisted)"}"#;
        apply(
            &mut m,
            &SseEvent {
                event: "audit".into(),
                data: failed.into(),
            },
        );
        assert!(!m.kill);
        apply(
            &mut m,
            &SseEvent {
                event: "settings".into(),
                data: r#"{"ui_locale":"tr","ui_theme":"dark","limits_chat_per_hour":20}"#.into(),
            },
        );
        assert_eq!(m.lang, Lang::Tr);
        apply(
            &mut m,
            &SseEvent {
                event: "settings".into(),
                data: r#"{"ui_locale":"en"}"#.into(),
            },
        );
        assert_eq!(m.lang, Lang::En);
        assert!(!m.notifications, "notifications are opt-in");
        apply(
            &mut m,
            &SseEvent {
                event: "settings".into(),
                data: r#"{"ui_locale":"en","system_notifications":true}"#.into(),
            },
        );
        assert!(m.notifications);
        let failed_on = failed.replace("on (not persisted)", "on");
        apply(
            &mut m,
            &SseEvent {
                event: "audit".into(),
                data: failed_on,
            },
        );
        assert!(!m.kill);
    }

    #[test]
    fn apply_keyword_alerts_capped() {
        let mut m = crate::tray::TrayModel::default();
        for _ in 0..(MAX_PENDING_ALERTS + 3) {
            apply(
                &mut m,
                &SseEvent {
                    event: "keyword_alert".into(),
                    data: r#"{"chat":"Ali","keyword":"acil"}"#.into(),
                },
            );
        }
        assert_eq!(m.alerts.len(), MAX_PENDING_ALERTS);
        assert_eq!(
            m.alerts[0],
            KeywordAlert {
                chat: "Ali".into(),
                keyword: "acil".into()
            }
        );
        apply(
            &mut m,
            &SseEvent {
                event: "keyword_alert".into(),
                data: "not json".into(),
            },
        );
        assert_eq!(m.alerts.len(), MAX_PENDING_ALERTS);
    }

    #[test]
    fn apply_daily_report() {
        let mut m = crate::tray::TrayModel::default();
        apply(
            &mut m,
            &SseEvent {
                event: "daily_report".into(),
                data: r#"{"agents":3,"read":41,"sent":6,"alerts":1,"denied":0}"#.into(),
            },
        );
        assert_eq!(
            m.daily,
            Some(DailyReport {
                agents: 3,
                read: 41,
                sent: 6,
                alerts: 1
            })
        );
    }

    #[test]
    fn apply_connect_requests() {
        let mut m = crate::tray::TrayModel::default();
        let ev = |d: &str| SseEvent {
            event: "connect_requests".into(),
            data: d.into(),
        };
        apply(
            &mut m,
            &ev(
                r#"{"requests":[{"id":"r1","kind":"oauth","client_name":"Claude Code","code":"K7P-Q2M","created_at":"x","expires_at":"y"}]}"#,
            ),
        );
        assert_eq!(
            m.pending,
            vec![PendingRequest {
                id: "r1".into(),
                client_name: "Claude Code".into(),
                code: "K7P-Q2M".into()
            }]
        );
        // Malformed events leave the list alone; an empty list clears it.
        apply(&mut m, &ev("{nope"));
        assert_eq!(m.pending.len(), 1);
        apply(&mut m, &ev(r#"{"requests":[]}"#));
        assert!(m.pending.is_empty());
    }
}
