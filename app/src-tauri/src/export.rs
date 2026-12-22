//! Saving an export (Activity log or Report as CSV or JSON) to the file the owner picked in the
//! save dialog. The webview has no file-system access of its own: it sends the text and the
//! chosen path, and this writes exactly that file, nothing else.

use std::path::Path;

/// Extensions an export may have.
const EXTENSIONS: [&str; 2] = ["csv", "json"];

/// Upper bound on one export (the audit log is paged; a report is small).
const MAX_BYTES: usize = 64 * 1024 * 1024;

/// Checks a path from the save dialog: absolute, ending in .csv or .json, inside an existing
/// folder, and not a folder itself. An existing file may be replaced: the dialog has already
/// asked the owner.
pub fn validate_path(path: &Path) -> Result<(), String> {
    if !path.is_absolute() {
        return Err("export path must be absolute".into());
    }
    let ext = path
        .extension()
        .and_then(|e| e.to_str())
        .map(|e| e.to_ascii_lowercase());
    if !ext.is_some_and(|e| EXTENSIONS.contains(&e.as_str())) {
        return Err("export file must end in .csv or .json".into());
    }
    if path.file_stem().is_none_or(|s| s.is_empty()) {
        return Err("export file needs a name".into());
    }
    match path.parent() {
        Some(dir) if dir.is_dir() => {}
        _ => return Err("the folder for the export does not exist".into()),
    }
    match std::fs::symlink_metadata(path) {
        Ok(m) if m.is_dir() => Err("export path is a folder".into()),
        Ok(m) if m.file_type().is_symlink() => Err("export path is a link".into()),
        _ => Ok(()),
    }
}

/// Writes `content` (UTF-8 text) to `path` after validate_path.
#[tauri::command]
pub fn save_export(path: String, content: String) -> Result<(), String> {
    if content.len() > MAX_BYTES {
        return Err("export is too large".into());
    }
    let p = Path::new(&path);
    validate_path(p)?;
    std::fs::write(p, content.as_bytes()).map_err(|e| format!("cannot write the export: {e}"))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tmp() -> std::path::PathBuf {
        let d = std::env::temp_dir().join(format!("ph-export-test-{}", std::process::id()));
        std::fs::create_dir_all(&d).unwrap();
        d
    }

    #[test]
    fn accepts_csv_and_json_in_an_existing_folder() {
        let d = tmp();
        assert!(validate_path(&d.join("activity.csv")).is_ok());
        assert!(validate_path(&d.join("report.JSON")).is_ok());
    }

    #[test]
    fn rejects_relative_paths_other_extensions_and_missing_folders() {
        let d = tmp();
        assert!(validate_path(Path::new("activity.csv")).is_err());
        assert!(validate_path(&d.join("activity.txt")).is_err());
        assert!(validate_path(&d.join("activity")).is_err());
        assert!(validate_path(&d.join(".csv")).is_err());
        assert!(validate_path(&d.join("missing").join("a.csv")).is_err());
    }

    #[test]
    fn never_replaces_a_folder() {
        let d = tmp();
        let dir = d.join("folder.csv");
        std::fs::create_dir_all(&dir).unwrap();
        assert!(validate_path(&dir).is_err());
        assert!(save_export(dir.to_string_lossy().into_owned(), "x".into()).is_err());
        assert!(dir.is_dir());
    }

    #[test]
    fn writes_exactly_the_given_text() {
        let d = tmp();
        let f = d.join("out.csv");
        save_export(
            f.to_string_lossy().into_owned(),
            "\u{feff}a,b\n1,2\n".into(),
        )
        .unwrap();
        assert_eq!(std::fs::read_to_string(&f).unwrap(), "\u{feff}a,b\n1,2\n");
    }
}
