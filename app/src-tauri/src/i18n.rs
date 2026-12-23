//! Tray strings in English and Turkish. The language follows the `ui_locale` setting
//! ("system" | "en" | "tr"), the same choice the window uses; "system" reads the macOS
//! preferred language.

/// Tray language.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Lang {
    #[default]
    En,
    Tr,
}

impl Lang {
    /// Resolves a `ui_locale` value. `system` is a BCP 47 tag such as "tr-TR" (or None).
    pub fn resolve(pref: &str, system: Option<&str>) -> Lang {
        match pref {
            "en" => Lang::En,
            "tr" => Lang::Tr,
            _ => match system {
                Some(s) if s.to_ascii_lowercase().starts_with("tr") => Lang::Tr,
                _ => Lang::En,
            },
        }
    }

    /// Resolves `pref` against the OS language.
    pub fn from_setting(pref: &str) -> Lang {
        Lang::resolve(pref, sys_locale::get_locale().as_deref())
    }

    pub fn strings(self) -> &'static Strings {
        match self {
            Lang::En => &EN,
            Lang::Tr => &TR,
        }
    }
}

/// Every user-visible tray string.
pub struct Strings {
    pub already_running: &'static str,
    pub starting: &'static str,
    /// Tooltip while a required update waits.
    pub update_required: &'static str,
    /// Tooltip while the data belongs to a newer version.
    pub newer_data: &'static str,
    pub whatsapp: &'static str,
    pub connected: &'static str,
    pub connecting: &'static str,
    pub waiting_qr: &'static str,
    pub logged_out: &'static str,
    pub disconnected: &'static str,
    pub retry: &'static str,
    pub stop_sending: &'static str,
    pub open_window: &'static str,
    pub quit: &'static str,
    /// "{client} wants to connect" (notification title, menu item). {client} is untrusted
    /// text reported by the client; it only goes into plain-text native UI.
    pub connect_wants: &'static str,
    /// Notification body; {code} is the matching code.
    pub connect_body: &'static str,
    /// Tooltip line; {n} is the number of pending requests.
    pub connect_pending: &'static str,
    /// Keyword alert notification title; {keyword} is the owner's keyword.
    pub alert_title: &'static str,
    /// Keyword alert notification body; {chat} is the chat's name (never message text).
    pub alert_body: &'static str,
    /// End-of-day summary notification title.
    pub daily_title: &'static str,
    /// End-of-day summary body; {agents}, {read}, {sent}, {alerts} are today's counts.
    pub daily_body: &'static str,
}

pub static EN: Strings = Strings {
    already_running: "Pigeonhole is already running",
    starting: "Starting service…",
    update_required: "Update required",
    newer_data: "A newer version is needed",
    whatsapp: "WhatsApp",
    connected: "Connected",
    connecting: "Connecting…",
    waiting_qr: "Waiting for QR scan",
    logged_out: "Logged out",
    disconnected: "Not connected",
    retry: "Try again",
    stop_sending: "Stop all sending",
    open_window: "Open window",
    quit: "Quit Pigeonhole",
    connect_wants: "{client} wants to connect",
    connect_body: "Code {code}. Click to approve or deny it in Pigeonhole.",
    connect_pending: "Agents waiting for approval: {n}",
    alert_title: "Keyword: {keyword}",
    alert_body: "New message in {chat}",
    daily_title: "Today in Pigeonhole",
    daily_body: "Agents: {agents} · Read: {read} · Sent: {sent} · Alerts: {alerts}",
};

pub static TR: Strings = Strings {
    already_running: "Pigeonhole zaten çalışıyor",
    starting: "Servis başlatılıyor…",
    update_required: "Güncelleme zorunlu",
    newer_data: "Daha yeni bir sürüm gerekli",
    whatsapp: "WhatsApp",
    connected: "Bağlı",
    connecting: "Bağlanıyor…",
    waiting_qr: "QR bekliyor",
    logged_out: "Oturum kapalı",
    disconnected: "Bağlı değil",
    retry: "Yeniden dene",
    stop_sending: "Gönderimi durdur",
    open_window: "Pencereyi aç",
    quit: "Pigeonhole'dan çık",
    connect_wants: "{client} bağlanmak istiyor",
    connect_body: "Kod {code}. Pigeonhole'da onaylamak veya reddetmek için tıklayın.",
    connect_pending: "Onay bekleyen ajanlar: {n}",
    alert_title: "Anahtar kelime: {keyword}",
    alert_body: "{chat} sohbetinde yeni mesaj",
    daily_title: "Bugün Pigeonhole'da",
    daily_body: "Agent: {agents} · Okunan: {read} · Gönderilen: {sent} · Uyarı: {alerts}",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn resolve_locale() {
        assert_eq!(Lang::resolve("en", Some("tr-TR")), Lang::En);
        assert_eq!(Lang::resolve("tr", Some("en-US")), Lang::Tr);
        assert_eq!(Lang::resolve("system", Some("tr-TR")), Lang::Tr);
        assert_eq!(Lang::resolve("system", Some("TR")), Lang::Tr);
        assert_eq!(Lang::resolve("system", Some("en-GB")), Lang::En);
        assert_eq!(Lang::resolve("system", Some("de-DE")), Lang::En);
        assert_eq!(Lang::resolve("system", None), Lang::En);
        assert_eq!(Lang::resolve("", Some("tr")), Lang::Tr);
        assert_eq!(Lang::resolve("garbage", Some("en")), Lang::En);
    }

    #[test]
    fn tables_complete() {
        for s in [&EN, &TR] {
            for v in [
                s.already_running,
                s.starting,
                s.update_required,
                s.newer_data,
                s.whatsapp,
                s.connected,
                s.connecting,
                s.waiting_qr,
                s.logged_out,
                s.disconnected,
                s.retry,
                s.stop_sending,
                s.open_window,
                s.quit,
            ] {
                assert!(!v.is_empty());
            }
        }
    }
}
