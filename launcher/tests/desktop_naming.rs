//! The names a user reads for the installed app must say Star Desktop, never
//! Paseo.
//!
//! The desktop app's user-visible names come from the packaging metadata that
//! electron-builder reads (`productName`, `executableName`, `shortcutName`,
//! `uninstallDisplayName`, the publisher and the Linux menu fields). That file
//! does not live here: it is the pinned upstream app plus `patches/`. So this
//! test replays the patches' added lines, in order, and checks the values the
//! build would ship. A patch that puts the old name back fails here instead of
//! shipping a "Paseo" entry in the Start Menu.
//!
//! The launcher's own names (the Start Menu path it writes, the app name it
//! looks for) are checked by the unit tests in `launcher/src/desktop.rs`.

use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

const STAR: &str = "Star Desktop";

/// Keys electron-builder turns into something a user reads: the product name
/// in the app list and the window, the executable, the Start Menu link, the
/// uninstall entry, the publisher, the downloaded installer's file name, and
/// the Linux menu fields.
const VISIBLE_KEYS: &[&str] = &[
    "productName",
    "executableName",
    "shortcutName",
    "uninstallDisplayName",
    "publisherName",
    "companyName",
    "vendor",
    "maintainer",
    "artifactName",
    "desktopName",
];

fn patches_dir() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("..")
        .join("patches")
}

/// Every patch file, in the order they are applied (`00*` sorts as text).
fn patch_files() -> Vec<PathBuf> {
    let mut files: Vec<PathBuf> = fs::read_dir(patches_dir())
        .expect("read the patches directory")
        .flatten()
        .map(|entry| entry.path())
        .filter(|path| path.extension().is_some_and(|ext| ext == "patch"))
        .collect();
    files.sort();
    assert!(
        !files.is_empty(),
        "no patches found in {}",
        patches_dir().display()
    );
    files
}

/// Replay the added lines and keep the last value each visible key is given.
/// That is the value the built app ships.
fn effective_names() -> BTreeMap<String, String> {
    let mut names = BTreeMap::new();
    for file in patch_files() {
        let body = fs::read_to_string(&file).expect("read a patch");
        for line in body.lines() {
            // Added content only. `+++ b/file` is a header, not a line.
            if line.starts_with("+++") {
                continue;
            }
            let Some(added) = line.strip_prefix('+') else {
                continue;
            };
            let Some((key, value)) = added.trim().split_once(':') else {
                continue;
            };
            let key = key.trim().trim_matches('"');
            if !VISIBLE_KEYS.contains(&key) {
                continue;
            }
            let value = value.trim().trim_matches('"').trim();
            names.insert(key.to_string(), value.to_string());
        }
    }
    names
}

/// The check the owner asked for: no name a user can see says Paseo.
#[test]
fn no_visible_name_says_paseo() {
    let names = effective_names();
    assert!(
        names.len() >= 5,
        "the patches should set the visible names; found {names:?}"
    );
    for (key, value) in &names {
        assert!(
            !value.to_lowercase().contains("paseo"),
            "{key} is {value:?}, and a user can see it"
        );
    }
}

/// The specific names in the owner's report: Start Menu entry, window title,
/// app name in the apps list, uninstall entry, publisher and installer.
#[test]
fn the_install_names_the_app_star_desktop() {
    let names = effective_names();
    for key in [
        "productName",
        "executableName",
        "shortcutName",
        "uninstallDisplayName",
        "vendor",
    ] {
        assert_eq!(
            names.get(key).map(String::as_str),
            Some(STAR),
            "{key} is the name a user reads, so it must be {STAR}; got {:?}",
            names.get(key)
        );
    }
    // The publisher is our company, not the upstream author.
    assert_eq!(
        names.get("publisherName").map(String::as_str),
        Some("GenLabs")
    );
    // The downloaded installer's file name starts with the product name.
    let installer = names.get("artifactName").expect("artifactName");
    assert!(
        installer.starts_with("Star-Desktop-"),
        "installer is named {installer:?}"
    );
}

/// electron-builder 26 rejects win.companyName and a top-level win.publisherName.
/// The publisher goes under win.signtoolOptions (0019), and company comes from
/// author.name in the desktop package.json (0013).
#[test]
fn publisher_and_company_use_supported_fields() {
    let names = effective_names();
    assert!(
        !names.contains_key("companyName"),
        "win.companyName is not an electron-builder 26 option; company comes from package.json author"
    );
    assert_eq!(
        names.get("publisherName").map(String::as_str),
        Some("GenLabs")
    );
    let metadata = fs::read_to_string(
        patches_dir().join("0013-our-feed-and-package-metadata.patch"),
    )
    .expect("read the package metadata patch");
    assert!(
        metadata.contains("+    \"name\": \"GenLabs\""),
        "desktop package.json author.name must be GenLabs for the CompanyName and Publisher values"
    );
}

/// Patch numbers must be unique: two patches with the same number apply in
/// filename order, and a branch that adds a number main already uses breaks
/// the patch set.
#[test]
fn patch_numbers_are_unique() {
    let mut numbers: Vec<String> = patch_files()
        .iter()
        .map(|path| {
            path.file_name()
                .and_then(|name| name.to_str())
                .and_then(|name| name.split('-').next())
                .unwrap_or_default()
                .to_string()
        })
        .collect();
    let before = numbers.len();
    numbers.sort();
    numbers.dedup();
    assert_eq!(before, numbers.len(), "two patches share a number");
}

/// The installer itself must remove an old `Paseo.lnk` left in the Start Menu
/// by a previous install or updater, on install and on uninstall.
#[test]
fn installer_removes_a_stale_paseo_start_menu_link() {
    let patch = fs::read_to_string(patches_dir().join("0019-windows-install-identity.patch"))
        .expect("read the install identity patch");
    assert!(
        patch.contains("include: scripts/installer.nsh"),
        "the installer must include the cleanup script"
    );
    assert!(
        patch.contains("Delete \"$SMPROGRAMS\\Paseo.lnk\""),
        "the installer must delete a stale Paseo.lnk file"
    );
    assert!(patch.contains("!macro customInstall"));
    assert!(patch.contains("!macro customUnInstall"));
}
