//! What the release feed says about an update beyond its files: whether installed versions below
//! some minimum must update (`required`) and which database version the release uses
//! (`schema_version`). scripts/update-policy.sh writes both into latest.json; see
//! docs/RELEASING.md. Pure logic; updater.rs applies it.

use std::path::Path;

use semver::Version;
use serde::{Deserialize, Serialize};
use serde_json::Value;

/// The database version this build supports (build.rs: the newest sidecar migration).
pub const SCHEMA_VERSION: &str = env!("PIGEONHOLE_SCHEMA_VERSION");

/// Longest reason shown. The feed is not signed, so its text is clipped and shown as plain text.
const MAX_REASON: usize = 600;

/// An update the owner has to install before going on.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Required {
    /// Versions below this one may not run any more.
    pub minimum_version: String,
    pub reason: Reason,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Reason {
    pub en: String,
    pub tr: String,
}

impl Required {
    /// Whether the version `current` is below the minimum. A version that cannot be parsed is
    /// never locked out.
    pub fn applies_to(&self, current: &str) -> bool {
        match (
            Version::parse(current),
            Version::parse(&self.minimum_version),
        ) {
            (Ok(cur), Ok(min)) => cur < min,
            _ => false,
        }
    }
}

fn clean(s: &str) -> String {
    s.chars()
        .filter(|c| !c.is_control())
        .take(MAX_REASON)
        .collect::<String>()
        .trim()
        .to_string()
}

/// The requirement in `feed` (latest.json) for an install of version `current`, if any. Ignored
/// when it is malformed, or when the offered version `offered` would not satisfy it: installing
/// that update would leave the app locked.
pub fn required(feed: &Value, current: &str, offered: &str) -> Option<Required> {
    let mut r: Required = match serde_json::from_value(feed.get("required")?.clone()) {
        Ok(r) => r,
        Err(e) => {
            log::warn!("update feed: malformed requirement ignored: {e}");
            return None;
        }
    };
    r.reason.en = clean(&r.reason.en);
    r.reason.tr = clean(&r.reason.tr);
    if r.applies_to(offered) {
        log::warn!(
            "update feed: {offered} is below its own minimum {}; requirement ignored",
            r.minimum_version
        );
        return None;
    }
    r.applies_to(current).then_some(r)
}

/// Whether the release in `feed` upgrades the database, so that this build could not open it
/// afterwards. False when the feed does not say.
pub fn one_way(feed: &Value) -> bool {
    let ours: u64 = SCHEMA_VERSION.parse().unwrap_or(u64::MAX);
    feed.get("schema_version")
        .and_then(Value::as_u64)
        .is_some_and(|v| v > ours)
}

/// The requirement remembered from an earlier run, if it still applies to `current`.
pub fn load(path: &Path, current: &str) -> Option<Required> {
    let r: Required = serde_json::from_str(&std::fs::read_to_string(path).ok()?).ok()?;
    r.applies_to(current).then_some(r)
}

/// Remembers `r` for the next start, or forgets it.
pub fn save(path: &Path, r: Option<&Required>) -> std::io::Result<()> {
    match r {
        Some(r) => {
            if let Some(dir) = path.parent() {
                std::fs::create_dir_all(dir)?;
            }
            std::fs::write(path, serde_json::to_vec(r)?)
        }
        None => match std::fs::remove_file(path) {
            Err(e) if e.kind() != std::io::ErrorKind::NotFound => Err(e),
            _ => Ok(()),
        },
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn feed(min: &str) -> Value {
        json!({ "version": "0.0.10", "required": {
            "minimum_version": min, "reason": { "en": "Security fix.", "tr": "Güvenlik düzeltmesi." } } })
    }

    #[test]
    fn required_below_the_minimum_only() {
        // 0.0.9 was required; the latest release, 0.0.10, still carries that minimum.
        let r = required(&feed("0.0.9"), "0.0.2", "0.0.10").expect("0.0.2 must update");
        assert_eq!(r.minimum_version, "0.0.9");
        assert_eq!(r.reason.tr, "Güvenlik düzeltmesi.");
        assert!(required(&feed("0.0.9"), "0.0.9", "0.0.10").is_none());
        // Numbers, not text: 0.0.10 is newer than 0.0.9.
        assert!(required(&feed("0.0.9"), "0.0.10", "0.0.11").is_none());
    }

    #[test]
    fn bad_requirements_never_lock() {
        assert!(required(&json!({ "version": "0.0.9" }), "0.0.2", "0.0.9").is_none());
        for bad in [
            json!(null),
            json!(true),
            json!({}),
            json!({ "minimum_version": "0.0.9" }),
        ] {
            assert!(required(&json!({ "required": bad }), "0.0.2", "0.0.9").is_none());
        }
        assert!(required(&feed("soon"), "0.0.2", "0.0.10").is_none());
        // The offered update would not lift it.
        assert!(required(&feed("0.1.0"), "0.0.2", "0.0.10").is_none());
    }

    #[test]
    fn reason_is_clipped_plain_text() {
        let mut f = feed("0.0.9");
        f["required"]["reason"]["en"] = json!(format!(" a\u{7}\n{}", "x".repeat(5000)));
        let r = required(&f, "0.0.2", "0.0.10").unwrap();
        assert!(r.reason.en.starts_with("ax"));
        assert!(r.reason.en.chars().count() <= MAX_REASON);
    }

    #[test]
    fn one_way_when_the_database_changes() {
        let ours: u64 = SCHEMA_VERSION.parse().expect("a number");
        assert!(ours >= 8);
        assert!(one_way(&json!({ "schema_version": ours + 1 })));
        assert!(!one_way(&json!({ "schema_version": ours })));
        assert!(!one_way(&json!({})));
        assert!(!one_way(&json!({ "schema_version": "x" })));
    }

    #[test]
    fn remembered_until_updated() {
        let dir = std::env::temp_dir().join(format!("ph-policy-{}", std::process::id()));
        let path = dir.join("sub").join("required-update.json");
        assert!(load(&path, "0.0.2").is_none());
        let r = required(&feed("0.0.9"), "0.0.2", "0.0.10").unwrap();
        save(&path, Some(&r)).unwrap();
        assert_eq!(load(&path, "0.0.2"), Some(r));
        assert!(load(&path, "0.0.9").is_none());
        save(&path, None).unwrap();
        save(&path, None).unwrap(); // already gone
        assert!(load(&path, "0.0.2").is_none());
        let _ = std::fs::remove_dir_all(dir);
    }
}
