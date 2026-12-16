//! Star Desktop bootstrap: keep Star Desktop installed as Star's app without
//! clicks, and keep Star wired into it as an ACP provider.
//!
//! Star Desktop is our build of the pinned upstream app (Patches in `patches/`
//! turn the upstream Electron app into Star Desktop). Star is one ACP provider
//! in its config, which both clients (the desktop app and the web UI the
//! daemon serves) read. `star desktop` writes that entry, so the app lists
//! Star next to its own providers.
//!
//! Runs on a background thread at startup. It never blocks the core and never
//! fails the launch. Installs are per-user (no admin needed) and version-tracked
//! with a marker file, so a present, current install costs one fast GitHub API
//! call and nothing else.
//!
//! The terminal belongs to the Go core by the time the network round-trip
//! finishes, so a message printed now would land on top of the running UI.
//! Progress and errors go to `~/bin/desktop.log`, and the one-line result is
//! queued for the launcher to print once it has the terminal back, so a failed
//! update is never silent.
//!
//! Per-OS strategy (silent, no elevation):
//!
//! - Windows: the NSIS `Star-Desktop-Setup-<version>-<arch>.exe` with `/S`, falling
//!   back to `msiexec /qn` per-user for `.msi`. The installer picks its own
//!   directory (electron-builder's per-user default is
//!   `%LOCALAPPDATA%\Programs\<productName>`), so the result is found by
//!   probing for the executable rather than assumed. The launcher also owns the
//!   Start Menu shortcut itself, since silent installs do not reliably leave one
//!   behind.
//! - macOS: `.dmg` mounted and copied straight into `~/Applications` (our
//!   release publishes no `.app.tar.gz`).
//! - Linux: `.AppImage` saved executable into `~/bin` plus a best-effort
//!   `.desktop` entry. (A `.deb` needs root, so it is never attempted.)
//!
//! The app used to be installed from Paseo's releases under the Paseo name.
//! That install is removed once per machine, before ours is installed, so the
//! user ends with one app and one shortcut. An install this launcher cannot
//! prove it made is left alone and logged.

use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Mutex, OnceLock};

use crate::update;

/// Marker file recording the installed desktop version (a release tag). A new
/// name keeps an old Paseo install from looking current, so it is migrated once.
const MARKER_FILE: &str = "star-desktop-version";
/// The marker our launcher wrote before the white-label. Its presence proves we
/// installed the old app, so we may remove it.
const LEGACY_MARKER_FILE: &str = "desktop-version";
/// Silent setup log, next to the marker. Never printed to the terminal.
const LOG_FILE: &str = "desktop.log";
/// Star Desktop installers are released in this repository, next to the
/// launcher and core they belong to. The release manifest is read through
/// `update::release_json`, which also accepts a local file for testing.
const APP_NAME: &str = "Star Desktop";
/// The name of the app this one replaces.
const LEGACY_APP_NAME: &str = "Paseo";

/// One-line results from the background install, waiting for the terminal.
static MESSAGES: OnceLock<Mutex<Vec<String>>> = OnceLock::new();

/// True while an install is writing files.
static INSTALLING: AtomicBool = AtomicBool::new(false);

/// Clears the installing flag however the install ends, including an early
/// return.
struct Installing;

impl Installing {
    fn begin() -> Self {
        INSTALLING.store(true, Ordering::SeqCst);
        Installing
    }
}

impl Drop for Installing {
    fn drop(&mut self) {
        INSTALLING.store(false, Ordering::SeqCst);
    }
}

/// Did the launcher exit while an install was still writing files?
///
/// The background thread dies with the process, so a short-lived launch can
/// end mid-install. That is not a quiet failure: the launcher says so on the
/// way out, and the next start tries again.
pub fn install_interrupted() -> bool {
    INSTALLING.load(Ordering::SeqCst)
}

/// Where the details of a desktop install are written.
pub fn log_file() -> PathBuf {
    update::install_dir().join(LOG_FILE)
}

fn message_queue() -> &'static Mutex<Vec<String>> {
    MESSAGES.get_or_init(|| Mutex::new(Vec::new()))
}

/// Take the queued user-facing lines.
///
/// The launcher prints them after the core exits, so they land on the screen
/// the user still owns instead of over the running UI.
pub fn take_messages() -> Vec<String> {
    match message_queue().lock() {
        Ok(mut queued) => std::mem::take(&mut *queued),
        Err(_) => Vec::new(),
    }
}

/// Record a result for the user: one line in the log, one line for the screen.
fn report(install_dir: &Path, message: String) {
    log_line(install_dir, &message);
    if let Ok(mut queued) = message_queue().lock() {
        queued.push(message);
    }
}

/// Queue a background core result through the same path as the desktop
/// results, so it is logged and shown once the core exits.
pub fn report_core_result(install_dir: &Path, message: String) {
    report(install_dir, message);
}

/// What the ensure did to the desktop app, for the one-line report.
enum Change {
    /// There was no app and now there is one.
    Installed(String),
    /// There was an older app and it was replaced.
    Updated(String),
}

/// Kick off the desktop ensure on a background thread. Never blocks.
pub fn ensure_desktop_async() {
    std::thread::spawn(|| {
        let install_dir = update::install_dir();
        match ensure_desktop(&install_dir) {
            Ok(Some(Change::Installed(tag))) => {
                report(&install_dir, format!("Star Desktop installed ({tag})."));
            }
            Ok(Some(Change::Updated(tag))) => {
                report(&install_dir, format!("Star Desktop updated to {tag}."));
            }
            Ok(None) => {}
            Err(error) => {
                report(
                    &install_dir,
                    format!("Star Desktop update failed: {error}. The installed app is unchanged."),
                );
            }
        }
    });
}

/// Append one line to the silent setup log. Best effort: a log that cannot be
/// written must never affect the launch, so failures are dropped.
fn log_line(install_dir: &Path, message: &str) {
    let _ = fs::create_dir_all(install_dir);
    if let Ok(mut file) = fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(install_dir.join(LOG_FILE))
    {
        let _ = writeln!(file, "{message}");
    }
}

/// Keep the desktop app at the latest release, unless the user turned
/// auto-update off.
///
/// The setting never takes an app away: with auto-update off, a missing app is
/// still installed (first-time setup), and a present one is left exactly as it
/// is. Both pieces move in the same startup pass, so the core and the desktop
/// app cannot drift a release apart.
fn ensure_desktop(install_dir: &Path) -> Result<Option<Change>, String> {
    // Wiring Star in is local, cheap and independent of Paseo's releases, so
    // it runs first: a release lookup that fails (offline, a rate limit) or
    // an install that fails must never leave a working desktop app without
    // Star. Its own failure is logged rather than returned, so it cannot hold
    // up the install either.
    if let Err(error) = ensure_star_provider(install_dir) {
        log_line(install_dir, &format!("star desktop: {error}"));
    }
    let present = install_present(install_dir);
    let mut change = None;
    // With auto-update off, a present app is left exactly as it is, but a
    // missing one is still installed: first-time setup is not an update.
    if !update::auto_update_disabled(install_dir) || !present {
        let asset = latest_desktop_asset()?;
        let tag = asset.tag.clone();
        let installed = marker_version(install_dir);
        if installed.as_deref() != Some(tag.as_str()) || !present {
            log_line(install_dir, &format!("setting up Star Desktop {tag}"));
            // One app, one shortcut: remove the app we installed before the
            // white-label. Stop if it cannot be removed, so two daemons never
            // fight for the same port.
            remove_legacy_install(install_dir)?;
            // Held across the install so an exit mid-install is reported
            // rather than passed off as "nothing to do".
            let _installing = Installing::begin();
            install_asset(install_dir, &asset)?;
            write_marker(install_dir, &tag)?;
            remove_legacy_leftovers(install_dir);
            log_line(install_dir, &format!("Star Desktop {tag} is ready"));
            change = Some(if present || installed.is_some() {
                Change::Updated(tag)
            } else {
                Change::Installed(tag)
            });
        }
    }

    // The silent NSIS install does not reliably leave a Start Menu entry,
    // so the launcher owns the shortcut itself. Cheap once it exists: a
    // single file-exists check on the background thread.
    #[cfg(target_os = "windows")]
    ensure_windows_shortcut()?;
    Ok(change)
}

/// One desktop installer found in the latest release.
struct DesktopAsset {
    /// The release tag, also the desktop version the marker records.
    tag: String,
    /// The asset file name, used to look up its sha256.
    name: String,
    /// Where the installer is downloaded from.
    url: String,
    /// Where the release's checksum list is downloaded from, if it has one.
    checksums_url: Option<String>,
}

/// Find the best desktop installer asset in the latest Star Desktop release.
///
/// The launcher and the desktop app come from the same release, so the same
/// manifest answers "what is the core version" and "what is the desktop
/// version": one tag.
fn latest_desktop_asset() -> Result<DesktopAsset, String> {
    let body = update::release_json()?;
    let (tag, name, url) = pick_asset(&body, asset_suffixes()).ok_or_else(|| {
        "latest release has no desktop installer asset for this platform".to_string()
    })?;
    Ok(DesktopAsset {
        tag,
        name,
        url,
        checksums_url: update::asset_url_of(&body, "checksums.txt"),
    })
}

/// Preferred asset filename suffixes, best first, for this platform.
/// Our Windows installers are `Star-Desktop-Setup-<version>-x64.exe` and
/// `-arm64.exe`, so the arch is what the suffix pins; `pick_asset_for_arch`
/// then keeps only this machine's build. `.msi` stays as a fallback in case a
/// release ships one instead.
#[cfg(target_os = "windows")]
fn asset_suffixes() -> &'static [&'static str] {
    &["-x64.exe", "-arm64.exe", ".msi"]
}

/// The release publishes `.dmg` images only; `install_mac_app` also accepts an
/// `.app.tar.gz`, which is a non-destructive extra rather than a preference.
#[cfg(target_os = "macos")]
fn asset_suffixes() -> &'static [&'static str] {
    &[".dmg", ".app.tar.gz"]
}

/// `.AppImage` runs from anywhere with no privileges; `.deb` needs root.
#[cfg(target_os = "linux")]
fn asset_suffixes() -> &'static [&'static str] {
    &[".appimage", ".deb"]
}

#[cfg(not(any(target_os = "windows", target_os = "macos", target_os = "linux")))]
fn asset_suffixes() -> &'static [&'static str] {
    &[".appimage"]
}

/// Pick the first asset whose name ends with one of `suffixes` (case
/// insensitive), honouring preference order. Returns
/// `(tag, asset name, download url)`; the tag is parsed from the download URL
/// (`/releases/download/<tag>/<asset>`), the same way the core updater does.
/// Only assets built for this machine's architecture are considered: a
/// wrong-arch install would write the marker and never retry.
fn pick_asset(body: &str, suffixes: &[&str]) -> Option<(String, String, String)> {
    pick_asset_for_arch(body, suffixes, arch_tokens())
}

/// Architecture tokens identifying builds for this machine.
fn arch_tokens() -> &'static [&'static str] {
    #[cfg(target_arch = "x86_64")]
    {
        &["x86_64", "x64", "amd64"]
    }
    #[cfg(target_arch = "aarch64")]
    {
        &["aarch64", "arm64"]
    }
    #[cfg(not(any(target_arch = "x86_64", target_arch = "aarch64")))]
    {
        &[]
    }
}

/// Every architecture token we recognise, for any machine.
const ANY_ARCH_TOKENS: &[&str] = &["x86_64", "x64", "amd64", "aarch64", "arm64"];

/// Does this asset name target this machine? A name carrying our arch token
/// is ours; a name with no arch token at all is treated as universal; a
/// name carrying another arch's token is for someone else.
fn name_matches_arch(name: &str, tokens: &[&str]) -> bool {
    let lowered = name.to_lowercase();
    if tokens.iter().any(|token| lowered.contains(token)) {
        return true;
    }
    !ANY_ARCH_TOKENS.iter().any(|token| lowered.contains(token))
}

fn pick_asset_for_arch(
    body: &str,
    suffixes: &[&str],
    arch: &[&str],
) -> Option<(String, String, String)> {
    let tag_name = update::tag_from_release(body);
    let mut found: Vec<(String, String)> = Vec::new();
    for block in body.split("\"name\"").skip(1) {
        let Some(rest) = block.trim_start().strip_prefix(':') else {
            continue;
        };
        let Some(rest) = rest.trim_start().strip_prefix('"') else {
            continue;
        };
        let Some(end) = rest.find('"') else {
            continue;
        };
        let name = rest[..end].to_string();
        let Some(key) = block.find("\"browser_download_url\"") else {
            continue;
        };
        let after = &block[key + "\"browser_download_url\"".len()..];
        let Some(after) = after.trim_start().strip_prefix(':') else {
            continue;
        };
        let Some(after) = after.trim_start().strip_prefix('"') else {
            continue;
        };
        let Some(end) = after.find('"') else {
            continue;
        };
        found.push((name, after[..end].to_string()));
    }
    for suffix in suffixes {
        if let Some((name, url)) = found.iter().find(|(name, _)| {
            name.to_lowercase().ends_with(suffix) && name_matches_arch(name, arch)
        }) {
            // A manifest made for a local test carries local download URLs, so
            // the tag comes from `tag_name`; the URL is only a fallback.
            let tag = tag_name.clone().or_else(|| {
                let rest = url.split_once("/download/")?.1;
                Some(rest.split('/').next()?.to_string())
            })?;
            if update::safe_version(&tag) {
                return Some((tag, name.clone(), url.clone()));
            }
        }
    }
    None
}

fn marker_path(install_dir: &Path) -> PathBuf {
    install_dir.join(MARKER_FILE)
}

fn marker_version(install_dir: &Path) -> Option<String> {
    let raw = fs::read_to_string(marker_path(install_dir)).ok()?;
    let version = raw.trim();
    if update::safe_version(version) {
        Some(version.to_string())
    } else {
        None
    }
}

fn write_marker(install_dir: &Path, version: &str) -> Result<(), String> {
    fs::create_dir_all(install_dir)
        .map_err(|e| format!("could not create install directory: {e}"))?;
    fs::write(marker_path(install_dir), version)
        .map_err(|e| format!("could not record desktop version: {e}"))?;
    Ok(())
}

/// Is the desktop app actually on disk where we put it?
fn install_present(install_dir: &Path) -> bool {
    #[cfg(target_os = "windows")]
    {
        let _ = install_dir;
        find_desktop_dir().is_some()
    }
    #[cfg(target_os = "macos")]
    {
        let _ = install_dir;
        macos_app_dir().is_dir() || any_star_app()
    }
    #[cfg(target_os = "linux")]
    {
        install_dir.join("star-desktop.AppImage").is_file()
    }
    #[cfg(not(any(target_os = "windows", target_os = "macos", target_os = "linux")))]
    {
        let _ = install_dir;
        false
    }
}

#[cfg(target_os = "windows")]
fn local_app_data() -> Option<PathBuf> {
    std::env::var_os("LOCALAPPDATA")
        .filter(|value| !value.is_empty())
        .map(PathBuf::from)
}

/// Locate the installed desktop app, wherever its installer put it.
///
/// The exact folder depends on the installer (Tauri's per-user default,
/// an older `/D`-style install under `Programs`, or a path restored from a
/// previous install), so this probes the known layouts and then looks for a
/// product folder one level down. Guessing wrong here is what makes the
/// launcher reinstall a perfectly good app on every launch.
#[cfg(target_os = "windows")]
fn find_desktop_dir() -> Option<PathBuf> {
    find_desktop_dir_in(&local_app_data()?)
}

/// Discovery body, taking the base folder so it is testable off Windows.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn find_desktop_dir_in(base: &Path) -> Option<PathBuf> {
    let programs = base.join("Programs");
    let named = [base.join(APP_NAME), programs.join(APP_NAME)];
    for dir in &named {
        if desktop_exe_in(dir).is_some() {
            return Some(dir.clone());
        }
    }
    for parent in [base, &programs] {
        let Ok(entries) = fs::read_dir(parent) else {
            continue;
        };
        for entry in entries.flatten() {
            let path = entry.path();
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if !path.is_dir()
                || !name.contains(&APP_NAME.to_lowercase())
                || named.contains(&path)
            {
                continue;
            }
            if desktop_exe_in(&path).is_some() {
                return Some(path);
            }
        }
    }
    None
}

/// The desktop executable inside `dir`, if that folder is a Star Desktop install:
/// `<App>.exe` preferred, else any non-uninstaller `.exe` carrying the
/// product's name. A folder with only unrelated executables is not one.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn desktop_exe_in(dir: &Path) -> Option<PathBuf> {
    desktop_exe_in_named(dir, APP_NAME)
}

/// The desktop executable inside `dir` for a product name, if any.
#[cfg(any(target_os = "windows", test))]
fn desktop_exe_in_named(dir: &Path, app_name: &str) -> Option<PathBuf> {
    let wanted = format!("{app_name}.exe").to_lowercase();
    let product = app_name.to_lowercase();
    let mut fallback: Option<PathBuf> = None;
    for entry in fs::read_dir(dir).ok()?.flatten() {
        let path = entry.path();
        if !path.is_file()
            || !path
                .extension()
                .is_some_and(|ext| ext.eq_ignore_ascii_case("exe"))
        {
            continue;
        }
        let name = path
            .file_name()
            .map(|name| name.to_string_lossy().to_lowercase())
            .unwrap_or_default();
        if name.starts_with("uninst") {
            continue;
        }
        if name == wanted {
            return Some(path);
        }
        if fallback.is_none() && name.contains(&product) {
            fallback = Some(path);
        }
    }
    fallback
}

#[cfg(target_os = "macos")]
fn applications_dir() -> PathBuf {
    update::home_dir().join("Applications")
}

#[cfg(target_os = "macos")]
fn macos_app_dir() -> PathBuf {
    applications_dir().join(format!("{APP_NAME}.app"))
}

/// A manually installed copy still counts: any `*Star Desktop*.app` in the
/// usual places means the user already has the desktop app.
#[cfg(target_os = "macos")]
fn any_star_app() -> bool {
    for dir in [applications_dir(), PathBuf::from("/Applications")] {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if name.contains(&APP_NAME.to_lowercase())
                && name.ends_with(".app")
                && entry.path().is_dir()
            {
                return true;
            }
        }
    }
    false
}

/// Download the asset, check it against the release's `checksums.txt`, and
/// install it with no prompts and no elevation.
///
/// A download that does not match the published hash never reaches the
/// installer, so a cut-off or corrupted transfer cannot leave a broken app.
fn install_asset(install_dir: &Path, asset: &DesktopAsset) -> Result<(), String> {
    let checksums = update::checksums_text(asset.checksums_url.as_deref())?;
    let bytes = update::download(&asset.url)?;
    if bytes.is_empty() {
        return Err("desktop download returned no data".to_string());
    }
    update::verify_bytes(&asset.name, &bytes, &checksums)?;
    let asset_name = asset.name.as_str();
    let lowered = asset_name.to_lowercase();
    #[cfg(target_os = "windows")]
    {
        let _ = install_dir;
        if lowered.ends_with("-setup.exe") || lowered.ends_with(".exe") {
            return install_nsis(&bytes);
        }
        if lowered.ends_with(".msi") {
            return install_msi(&bytes);
        }
    }
    #[cfg(target_os = "macos")]
    {
        let _ = install_dir;
        if lowered.ends_with(".app.tar.gz") || lowered.ends_with(".tgz") {
            return install_mac_app(&bytes);
        }
        if lowered.ends_with(".dmg") {
            return install_dmg(&bytes);
        }
    }
    #[cfg(target_os = "linux")]
    {
        if lowered.ends_with(".appimage") {
            return install_appimage(install_dir, &bytes);
        }
    }
    #[cfg(not(any(target_os = "windows", target_os = "macos", target_os = "linux")))]
    {
        let _ = (install_dir, asset_name);
    }
    Err(format!("no silent install path for {asset_name}"))
}

/// NSIS install, silent and per-user.
///
/// No `/D`: the Tauri template decides the folder itself (and may ignore or
/// mangle an override containing spaces), so the install is run plainly and
/// the result is located afterwards rather than assumed.
#[cfg(target_os = "windows")]
fn install_nsis(installer_bytes: &[u8]) -> Result<(), String> {
    let staging =
        std::env::temp_dir().join(format!("star-desktop-setup-{}.exe", std::process::id()));
    fs::write(&staging, installer_bytes)
        .map_err(|e| format!("could not stage the desktop installer: {e}"))?;
    let status = std::process::Command::new(&staging)
        .arg("/S")
        .status()
        .map_err(|e| format!("could not run the desktop installer: {e}"))?;
    let _ = fs::remove_file(&staging);
    if !status.success() {
        return Err("desktop installer reported failure".to_string());
    }
    if find_desktop_dir().is_none() {
        return Err(format!(
            "desktop installer finished but no Star Desktop app was found in {}",
            probed_dirs()
        ));
    }
    Ok(())
}

/// The folders a search covers, for the error message only.
#[cfg(target_os = "windows")]
fn probed_dirs() -> String {
    let base = match local_app_data() {
        Some(base) => base,
        None => return "the local app-data directory (not set)".to_string(),
    };
    format!(
        "{} or {}",
        base.join(APP_NAME).display(),
        base.join("Programs").display()
    )
}

/// MSI install, silent and per-user (`MSIINSTALLPERUSER` needs no elevation).
#[cfg(target_os = "windows")]
fn install_msi(msi_bytes: &[u8]) -> Result<(), String> {
    let staging = std::env::temp_dir().join(format!("star-desktop-{}.msi", std::process::id()));
    fs::write(&staging, msi_bytes)
        .map_err(|e| format!("could not stage the desktop installer: {e}"))?;
    let status = std::process::Command::new("msiexec")
        .args([
            "/qn",
            "/norestart",
            "/i",
            &staging.to_string_lossy(),
            "MSIINSTALLPERUSER=1",
            "ALLUSERS=2",
        ])
        .status()
        .map_err(|e| format!("could not run msiexec: {e}"))?;
    let _ = fs::remove_file(&staging);
    if !status.success() {
        return Err("desktop installer reported failure".to_string());
    }
    Ok(())
}

/// Make sure the desktop app is in the Start Menu.
///
/// The silent NSIS install does not reliably create a Start Menu entry, so
/// the launcher owns the shortcut itself:
/// `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Star Desktop\Star Desktop.lnk`.
/// Creating it is idempotent and also repairs installs from before this
/// step existed. An MSI install that already left its own shortcut behind
/// is left alone.
#[cfg(target_os = "windows")]
fn ensure_windows_shortcut() -> Result<(), String> {
    let appdata = std::env::var_os("APPDATA")
        .filter(|value| !value.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| "could not locate the app-data directory".to_string())?;
    let link = start_menu_link_in(&appdata);
    // The installer may leave its own flat `Star Desktop.lnk` beside the
    // folder this launcher uses. Either one is the single entry the user
    // should see, so a present one is left alone rather than duplicated.
    if link.is_file() || flat_start_menu_link_in(&appdata).is_file() {
        return Ok(());
    }
    let dir = find_desktop_dir()
        .ok_or_else(|| "desktop app folder has no executable to link".to_string())?;
    let target = pick_main_exe(&dir, APP_NAME)
        .ok_or_else(|| "desktop app folder has no executable to link".to_string())?;
    if let Some(parent) = link.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("could not create the Start Menu folder: {e}"))?;
    }
    create_shortcut(&link, &target, &dir)
}

/// Join the Start Menu link path under an app-data dir. Pure for tests;
/// the only caller fills in `%APPDATA%`.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn start_menu_link_in(appdata: &Path) -> PathBuf {
    start_menu_programs_in(appdata)
        .join(APP_NAME)
        .join(format!("{APP_NAME}.lnk"))
}

/// The flat link electron-builder's NSIS installer writes, if it wrote one.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn flat_start_menu_link_in(appdata: &Path) -> PathBuf {
    start_menu_programs_in(appdata).join(format!("{APP_NAME}.lnk"))
}

#[cfg(any(target_os = "windows", test))]
fn start_menu_programs_in(appdata: &Path) -> PathBuf {
    appdata
        .join("Microsoft")
        .join("Windows")
        .join("Start Menu")
        .join("Programs")
}

/// Pick the executable a shortcut should point at: `<App>.exe` when it is
/// there, otherwise the first non-uninstaller `.exe` in the folder.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn pick_main_exe(dir: &Path, app_name: &str) -> Option<PathBuf> {
    let wanted = format!("{app_name}.exe").to_lowercase();
    let mut fallback: Option<PathBuf> = None;
    for entry in fs::read_dir(dir).ok()?.flatten() {
        let path = entry.path();
        if !path.is_file() {
            continue;
        }
        if !path
            .extension()
            .is_some_and(|ext| ext.eq_ignore_ascii_case("exe"))
        {
            continue;
        }
        let name = path
            .file_name()
            .map(|name| name.to_string_lossy().to_lowercase())
            .unwrap_or_default();
        if name == wanted {
            return Some(path);
        }
        if fallback.is_none() && !name.starts_with("uninstall") && !name.starts_with("uninst") {
            fallback = Some(path);
        }
    }
    fallback
}

/// Create a `.lnk` through the built-in Windows shell object. PowerShell
/// ships with Windows, so this needs nothing extra installed.
#[cfg(target_os = "windows")]
fn create_shortcut(link: &Path, target: &Path, workdir: &Path) -> Result<(), String> {
    let script = format!(
        "$ws = New-Object -ComObject WScript.Shell; \
         $sc = $ws.CreateShortcut('{}'); \
         $sc.TargetPath = '{}'; $sc.WorkingDirectory = '{}'; $sc.Save()",
        ps_quote(&link.to_string_lossy()),
        ps_quote(&target.to_string_lossy()),
        ps_quote(&workdir.to_string_lossy()),
    );
    let status = std::process::Command::new("powershell")
        .args(["-NoProfile", "-NonInteractive", "-Command", &script])
        .status()
        .map_err(|e| format!("could not create the Start Menu shortcut: {e}"))?;
    if !status.success() {
        return Err("could not create the Start Menu shortcut".to_string());
    }
    Ok(())
}

/// Quote a value for embedding in a single-quoted PowerShell literal.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn ps_quote(value: &str) -> String {
    value.replace('\'', "''")
}

/// Extract a `.app.tar.gz` straight into `~/Applications`.
/// No installer UI, no elevation.
#[cfg(target_os = "macos")]
fn install_mac_app(archive_bytes: &[u8]) -> Result<(), String> {
    use std::io::{Cursor, Read};
    let gz = flate2::read::GzDecoder::new(Cursor::new(archive_bytes));
    let mut archive = tar::Archive::new(gz);
    let entries = archive
        .entries()
        .map_err(|e| format!("could not read the desktop archive: {e}"))?;
    // The bundle root is the first `<Name>.app` directory in the archive.
    let mut root: Option<std::ffi::OsString> = None;
    let mut pending: Vec<(PathBuf, Vec<u8>, u32)> = Vec::new();
    for entry in entries {
        let mut entry = entry.map_err(|e| format!("could not read archive entry: {e}"))?;
        let path = entry
            .path()
            .map_err(|e| format!("bad path in archive: {e}"))?
            .to_path_buf();
        let mut parts = path.components();
        let Some(first) = parts.next() else {
            continue;
        };
        let first = first.as_os_str();
        if !first.to_string_lossy().ends_with(".app") {
            continue;
        }
        if root.is_none() {
            root = Some(first.to_os_string());
        }
        if root.as_deref() != Some(first) {
            continue;
        }
        let mut buf = Vec::new();
        entry
            .read_to_end(&mut buf)
            .map_err(|e| format!("could not read archive entry: {e}"))?;
        #[cfg(unix)]
        let mode = entry
            .header()
            .mode()
            .map_err(|e| format!("could not read entry permissions: {e}"))?;
        #[cfg(not(unix))]
        let mode = 0o644;
        pending.push((path, buf, mode));
    }
    let Some(root) = root else {
        return Err("desktop archive contains no .app bundle".to_string());
    };
    let dest_root = applications_dir().join(&root);
    if dest_root.exists() {
        fs::remove_dir_all(&dest_root)
            .map_err(|e| format!("could not replace the existing desktop app: {e}"))?;
    }
    for (path, buf, mode) in pending {
        let dest = applications_dir().join(&path);
        if let Some(parent) = dest.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("could not create app directory: {e}"))?;
        }
        // Tar entries for directories have no content; create them.
        if buf.is_empty() && path.to_string_lossy().ends_with('/') {
            fs::create_dir_all(&dest)
                .map_err(|e| format!("could not create app directory: {e}"))?;
            continue;
        }
        fs::write(&dest, &buf).map_err(|e| format!("could not write app file: {e}"))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let _ = fs::set_permissions(&dest, fs::Permissions::from_mode(mode));
        }
    }
    if !dest_root.is_dir() {
        return Err("desktop install finished but the app bundle is missing".to_string());
    }
    Ok(())
}

/// Quiet `.dmg` fallback: mount, copy the bundle, detach.
#[cfg(target_os = "macos")]
fn install_dmg(dmg_bytes: &[u8]) -> Result<(), String> {
    let staging = std::env::temp_dir().join(format!("star-desktop-{}.dmg", std::process::id()));
    fs::write(&staging, dmg_bytes)
        .map_err(|e| format!("could not stage the desktop installer: {e}"))?;
    let mount = PathBuf::from(format!("/tmp/star-desktop-mnt-{}", std::process::id()));
    let _ = fs::remove_dir_all(&mount);
    fs::create_dir_all(&mount).map_err(|e| format!("could not create mount point: {e}"))?;
    let result = (|| -> Result<(), String> {
        let status = std::process::Command::new("hdiutil")
            .args([
                "attach",
                "-nobrowse",
                "-mountpoint",
                &mount.to_string_lossy(),
                &staging.to_string_lossy(),
            ])
            .status()
            .map_err(|e| format!("could not mount the desktop image: {e}"))?;
        if !status.success() {
            return Err("could not mount the desktop image".to_string());
        }
        let mut bundle: Option<PathBuf> = None;
        let entries =
            fs::read_dir(&mount).map_err(|e| format!("could not read the mounted image: {e}"))?;
        for entry in entries.flatten() {
            let path = entry.path();
            if path.extension().is_some_and(|ext| ext == "app") && path.is_dir() {
                bundle = Some(path);
                break;
            }
        }
        let Some(bundle) = bundle else {
            return Err("desktop image contains no .app bundle".to_string());
        };
        let file_name = bundle
            .file_name()
            .ok_or_else(|| "desktop bundle has no name".to_string())?;
        let dest = applications_dir().join(file_name);
        if dest.exists() {
            fs::remove_dir_all(&dest)
                .map_err(|e| format!("could not replace the existing desktop app: {e}"))?;
        }
        fs::create_dir_all(applications_dir())
            .map_err(|e| format!("could not create ~/Applications: {e}"))?;
        let status = std::process::Command::new("cp")
            .args(["-R", &bundle.to_string_lossy(), &dest.to_string_lossy()])
            .status()
            .map_err(|e| format!("could not copy the desktop app: {e}"))?;
        if !status.success() {
            return Err("could not copy the desktop app".to_string());
        }
        Ok(())
    })();
    let _ = std::process::Command::new("hdiutil")
        .args(["detach", &mount.to_string_lossy(), "-quiet"])
        .status();
    let _ = fs::remove_file(&staging);
    let _ = fs::remove_dir_all(&mount);
    result
}

/// AppImage: save it executable into the install dir and register a menu
/// entry. Nothing here needs privileges.
///
/// The verified download lands in a temporary file first and is renamed over
/// the old one, so an interrupted write never leaves a half-written app in
/// place of a working one.
#[cfg(target_os = "linux")]
fn install_appimage(install_dir: &Path, bytes: &[u8]) -> Result<(), String> {
    use std::os::unix::fs::PermissionsExt;
    fs::create_dir_all(install_dir)
        .map_err(|e| format!("could not create install directory: {e}"))?;
    let dest = install_dir.join("star-desktop.AppImage");
    let staging = install_dir.join(format!(".star-desktop.AppImage.tmp-{}", std::process::id()));
    fs::write(&staging, bytes).map_err(|e| format!("could not save the desktop app: {e}"))?;
    fs::set_permissions(&staging, fs::Permissions::from_mode(0o755))
        .map_err(|e| format!("could not make the desktop app executable: {e}"))?;
    if fs::rename(&staging, &dest).is_err() {
        let _ = fs::remove_file(&dest);
        fs::rename(&staging, &dest)
            .map_err(|e| format!("could not activate the desktop app: {e}"))?;
    };
    // Best effort: show up in app menus. A missing entry never fails setup.
    let apps_dir = update::home_dir().join(".local/share/applications");
    if fs::create_dir_all(&apps_dir).is_ok() {
        let entry = format!(
            "[Desktop Entry]\nType=Application\nName={APP_NAME}\nExec={}\nTerminal=false\nCategories=Development;\n",
            dest.to_string_lossy()
        );
        let _ = fs::write(apps_dir.join("star-desktop.desktop"), entry);
    }
    Ok(())
}

/// Remove the app this launcher installed before the white-label, once.
///
/// Only an install we can prove we made is removed: our old marker file is the
/// proof. Anything else, such as a hand-installed copy, is left alone and
/// logged. A managed install whose uninstaller fails stops the whole setup, so
/// the user never ends with two daemons and one port.
fn remove_legacy_install(install_dir: &Path) -> Result<(), String> {
    if !install_dir.join(LEGACY_MARKER_FILE).is_file() {
        if legacy_desktop_present() {
            log_line(
                install_dir,
                "found an old desktop app this launcher did not install; leaving it alone",
            );
        }
        return Ok(());
    }
    #[cfg(target_os = "windows")]
    {
        let _ = install_dir;
        if let Some(dir) = find_legacy_desktop_dir() {
            let uninstaller = find_uninstaller(&dir).ok_or_else(|| {
                format!(
                    "could not remove the old desktop app: no uninstaller in {}",
                    dir.display()
                )
            })?;
            let status = std::process::Command::new(&uninstaller)
                .arg("/S")
                .status()
                .map_err(|e| format!("could not run the old desktop uninstaller: {e}"))?;
            if !status.success() {
                return Err("the old desktop app could not be removed; setup stopped".to_string());
            }
        }
    }
    #[cfg(target_os = "macos")]
    {
        let _ = install_dir;
        for dir in [applications_dir(), PathBuf::from("/Applications")] {
            let old = dir.join(format!("{LEGACY_APP_NAME}.app"));
            // Only ~/Applications is ours to remove without elevation.
            if old.is_dir() && dir == applications_dir() {
                fs::remove_dir_all(&old)
                    .map_err(|e| format!("could not remove the old desktop app: {e}"))?;
            }
        }
    }
    #[cfg(target_os = "linux")]
    {
        let _ = fs::remove_file(install_dir.join("paseo.AppImage"));
        let _ = fs::remove_file(
            update::home_dir()
                .join(".local/share/applications")
                .join("paseo.desktop"),
        );
        log_line(install_dir, "removed the old desktop app");
    }
    let _ = fs::remove_file(install_dir.join(LEGACY_MARKER_FILE));
    Ok(())
}

/// Remove what the old installer left behind after ours is installed.
fn remove_legacy_leftovers(install_dir: &Path) {
    #[cfg(target_os = "windows")]
    {
        if let Some(appdata) = std::env::var_os("APPDATA") {
            let old = PathBuf::from(appdata)
                .join("Microsoft")
                .join("Windows")
                .join("Start Menu")
                .join("Programs")
                .join(LEGACY_APP_NAME);
            let _ = fs::remove_dir_all(old);
        }
    }
    #[cfg(target_os = "macos")]
    {
        let old = applications_dir().join(format!("{LEGACY_APP_NAME}.app"));
        let _ = fs::remove_dir_all(old);
    }
    #[cfg(not(any(target_os = "windows", target_os = "macos")))]
    {
        let _ = install_dir;
    }
}

/// Is any build of the old app still installed where a user would look?
fn legacy_desktop_present() -> bool {
    #[cfg(target_os = "windows")]
    {
        find_legacy_desktop_dir().is_some()
    }
    #[cfg(target_os = "macos")]
    {
        [applications_dir(), PathBuf::from("/Applications")]
            .iter()
            .any(|dir| dir.join(format!("{LEGACY_APP_NAME}.app")).is_dir())
    }
    #[cfg(target_os = "linux")]
    {
        update::home_dir().join("bin/paseo.AppImage").is_file()
            || update::home_dir()
                .join(".local/share/applications/paseo.desktop")
                .is_file()
    }
    #[cfg(not(any(target_os = "windows", target_os = "macos", target_os = "linux")))]
    {
        false
    }
}

/// Locate a Paseo install folder, for the one-time migration only.
#[cfg(target_os = "windows")]
fn find_legacy_desktop_dir() -> Option<PathBuf> {
    let base = local_app_data()?;
    let programs = base.join("Programs");
    let named = [base.join(LEGACY_APP_NAME), programs.join(LEGACY_APP_NAME)];
    for dir in &named {
        if desktop_exe_in_named(dir, LEGACY_APP_NAME).is_some() {
            return Some(dir.clone());
        }
    }
    for parent in [&base, &programs] {
        let Ok(entries) = fs::read_dir(parent) else {
            continue;
        };
        for entry in entries.flatten() {
            let path = entry.path();
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if path.is_dir()
                && name.contains(&LEGACY_APP_NAME.to_lowercase())
                && desktop_exe_in_named(&path, LEGACY_APP_NAME).is_some()
            {
                return Some(path);
            }
        }
    }
    None
}

/// Pick the uninstaller for a folder, which is the `Uninstall*.exe`.
#[cfg(target_os = "windows")]
fn find_uninstaller(dir: &Path) -> Option<PathBuf> {
    for entry in fs::read_dir(dir).ok()?.flatten() {
        let path = entry.path();
        let name = entry.file_name().to_string_lossy().to_lowercase();
        if path.is_file() && name.starts_with("uninst") && name.ends_with(".exe") {
            return Some(path);
        }
    }
    None
}

/// Register Star as an ACP provider in Star Desktop's config, so the app lists
/// Star next to its own providers on first start.
///
/// The core owns that merge (`star paseo`) rather than repeating the JSON
/// surgery here: it is tested, it preserves every other key, and a change to
/// Star Desktop's config format does not need a launcher release. The entry
/// names the launcher by its absolute path, so the app can spawn Star from a GUI
/// session whose PATH does not carry the install directory.
fn ensure_star_provider(install_dir: &Path) -> Result<(), String> {
    let core = update::find_core_in(install_dir);
    if !core.is_file() {
        return Err("Star is not wired into Star Desktop: the core is missing".to_string());
    }
    // The core cannot see this executable when it runs, and the launcher is
    // not always next to the core (a release archive extracted outside
    // ~/bin), so its own path is passed along: the app is given an absolute
    // path no matter where the launcher runs from.
    let launcher = std::env::current_exe().unwrap_or_default();
    let status = std::process::Command::new(&core)
        .arg("desktop")
        .env("STAR_LAUNCHER_PATH", &launcher)
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .status()
        .map_err(|e| format!("could not wire Star into Star Desktop: {e}"))?;
    if !status.success() {
        return Err(
            "could not wire Star into Star Desktop; run `star desktop` to see why".to_string(),
        );
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A fresh, empty stand-in for `%LOCALAPPDATA%`.
    fn temp_base(label: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "paseo-{label}-{}-{:?}",
            std::process::id(),
            std::thread::current().id()
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).expect("create base");
        dir
    }

    /// Our v0.20.2 asset names, as the release publishes them.
    const RELEASE_JSON: &str = r#"{
        "tag_name": "v0.20.2",
        "assets": [
            {"name": "Star-Desktop-Setup-0.20.2-x64.exe",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-Setup-0.20.2-x64.exe"},
            {"name": "Star-Desktop-Setup-0.20.2-arm64.exe",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-Setup-0.20.2-arm64.exe"},
            {"name": "Star-Desktop-0.20.2-arm64.dmg",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-0.20.2-arm64.dmg"},
            {"name": "Star-Desktop-0.20.2-x64.dmg",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-0.20.2-x64.dmg"},
            {"name": "Star-Desktop-x86_64.AppImage",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-x86_64.AppImage"},
            {"name": "Star-Desktop-0.20.2-amd64.deb",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-0.20.2-amd64.deb"},
            {"name": "Star-Desktop-0.20.2-x86_64.rpm",
             "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-0.20.2-x86_64.rpm"}
        ]
    }"#;

    #[test]
    fn prefers_windows_setup_for_this_arch() {
        let picked = pick_asset_for_arch(
            RELEASE_JSON,
            &["-x64.exe", "-arm64.exe", ".msi"],
            &["x86_64", "x64", "amd64"],
        )
        .expect("pick windows asset");
        assert_eq!(picked.0, "v0.20.2");
        assert!(picked.1.ends_with("-x64.exe"), "picked {}", picked.1);
        assert!(picked.2.contains("/download/v0.20.2/"));
    }

    #[test]
    fn prefers_dmg_on_macos() {
        let picked = pick_asset_for_arch(
            RELEASE_JSON,
            &[".dmg", ".app.tar.gz"],
            &["aarch64", "arm64"],
        )
        .expect("pick macos asset");
        assert_eq!(picked.0, "v0.20.2");
        assert!(picked.1.ends_with("-arm64.dmg"), "picked {}", picked.1);
    }

    #[test]
    fn prefers_appimage_over_deb_case_insensitively() {
        // The AppImage carries `x86_64` while the deb carries `amd64`, so the
        // test has to pass the same three tokens `arch_tokens` does here.
        let picked = pick_asset_for_arch(
            RELEASE_JSON,
            &[".appimage", ".deb"],
            &["x86_64", "x64", "amd64"],
        )
        .expect("pick linux asset");
        assert_eq!(picked.0, "v0.20.2");
        assert!(picked.1.to_lowercase().ends_with(".appimage"));
    }

    #[test]
    fn keeps_msi_as_a_fallback() {
        // No NSIS uploader ran: the MSI is still a valid pick.
        const BODY: &str = r#"{
            "assets": [
                {"name": "Star-Desktop_0.20.2_x64_en-US.msi",
                 "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop_0.20.2_x64_en-US.msi"}
            ]
        }"#;
        let picked = pick_asset_for_arch(BODY, &["-x64.exe", "-arm64.exe", ".msi"], &["x64"])
            .expect("fall back to msi");
        assert!(picked.1.ends_with(".msi"));
    }

    #[test]
    fn no_matching_asset_is_none() {
        assert!(pick_asset_for_arch(RELEASE_JSON, &[".snap"], &["x64"]).is_none());
        assert!(pick_asset_for_arch("{}", &["-x64.exe"], &["x64"]).is_none());
    }

    #[test]
    fn wrong_arch_assets_are_skipped() {
        // Mirrors the real release: the arm64 Windows setup is listed before
        // the x64 one, but each machine must pick its own build.
        const BODY: &str = r#"{
            "assets": [
                {"name": "Star-Desktop-Setup-0.20.2-arm64.exe",
                 "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-Setup-0.20.2-arm64.exe"},
                {"name": "Star-Desktop-Setup-0.20.2-x64.exe",
                 "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.20.2/Star-Desktop-Setup-0.20.2-x64.exe"}
            ]
        }"#;
        let picked = pick_asset_for_arch(
            BODY,
            &["-x64.exe", "-arm64.exe"],
            &["x86_64", "x64", "amd64"],
        )
        .expect("pick windows asset for x64");
        assert!(picked.1.ends_with("-x64.exe"), "picked {}", picked.1);
        let picked = pick_asset_for_arch(BODY, &["-x64.exe", "-arm64.exe"], &["aarch64", "arm64"])
            .expect("pick windows asset for arm64");
        assert!(picked.1.ends_with("-arm64.exe"), "picked {}", picked.1);
        // With only foreign-arch assets available there is no pick at all,
        // rather than a broken install (RELEASE_JSON has amd64-only Linux
        // assets).
        assert!(
            pick_asset_for_arch(RELEASE_JSON, &[".appimage", ".deb"], &["aarch64", "arm64"])
                .is_none()
        );
    }

    #[test]
    fn archless_names_are_universal() {
        assert!(name_matches_arch("Star-Desktop.AppImage", &["amd64"]));
        assert!(name_matches_arch("Star-Desktop_x64-setup.exe", &["x64"]));
        assert!(!name_matches_arch("Star-Desktop_aarch64.dmg", &["x64"]));
    }

    #[test]
    fn results_wait_for_the_terminal_and_are_taken_once() {
        // Whatever earlier tests left behind, the queue starts empty for this
        // check only if nothing else is running; take it first so the count
        // below is ours.
        let dir = temp_base("messages");
        let _ = take_messages();
        report(&dir, "Star Desktop updated to v0.21.1.".to_string());
        assert_eq!(
            take_messages(),
            vec!["Star Desktop updated to v0.21.1.".to_string()]
        );
        assert!(take_messages().is_empty(), "a message is shown once");
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn an_interrupted_install_is_reported() {
        assert!(!install_interrupted());
        {
            let _installing = Installing::begin();
            assert!(install_interrupted());
        }
        assert!(!install_interrupted(), "the flag clears on every exit path");
    }

    #[test]
    fn marker_roundtrip() {
        let dir = std::env::temp_dir().join(format!(
            "paseo-test-{}-{:?}",
            std::process::id(),
            std::thread::current().id()
        ));
        let _ = fs::remove_dir_all(&dir);
        assert!(marker_version(&dir).is_none());
        write_marker(&dir, "v0.1.115").expect("write marker");
        assert_eq!(marker_version(&dir).as_deref(), Some("v0.1.115"));
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn shortcut_exe_prefers_product_over_uninstaller() {
        let dir = std::env::temp_dir().join(format!(
            "paseo-exe-{}-{:?}",
            std::process::id(),
            std::thread::current().id()
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Uninstall Star Desktop.exe"), b"x").expect("write");
        fs::write(dir.join("readme.txt"), b"x").expect("write");
        assert!(pick_main_exe(&dir, "Star Desktop").is_none());
        fs::write(dir.join("Star Desktop.exe"), b"x").expect("write");
        assert_eq!(
            pick_main_exe(&dir, "Star Desktop"),
            Some(dir.join("Star Desktop.exe"))
        );
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn shortcut_path_matches_electron_builder_layout() {
        // Built with joins so the assertion holds on any host separator;
        // on Windows this is the `Programs\Paseo\Paseo.lnk` layout the
        // Start Menu indexer picks up.
        let base = Path::new("AppData");
        let link = start_menu_link_in(base);
        assert_eq!(
            link,
            base.join("Microsoft")
                .join("Windows")
                .join("Start Menu")
                .join("Programs")
                .join("Star Desktop")
                .join("Star Desktop.lnk")
        );
    }

    #[test]
    fn the_installers_flat_shortcut_is_recognised() {
        // NSIS writes `Programs\Star Desktop.lnk`; the launcher writes
        // `Programs\Star Desktop\Star Desktop.lnk`. Both are one entry named
        // Star Desktop, so a present one must stop a second from appearing.
        let base = Path::new("AppData");
        assert_eq!(
            flat_start_menu_link_in(base),
            base.join("Microsoft")
                .join("Windows")
                .join("Start Menu")
                .join("Programs")
                .join("Star Desktop.lnk")
        );
    }

    /// electron-builder's per-user install lands in
    /// `%LOCALAPPDATA%\Programs\<productName>`. Missing that made the
    /// launcher report a successful install as "app is not where expected"
    /// forever.
    #[test]
    fn finds_app_in_programs_default_folder() {
        let base = temp_base("programs-default");
        let dir = base.join("Programs").join("Star Desktop");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Star Desktop.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), Some(dir));
        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn finds_app_installed_directly_under_app_data() {
        // An older or unusual install can still put the folder here.
        let base = temp_base("flat");
        let dir = base.join("Star Desktop");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Star Desktop.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), Some(dir));
        let _ = fs::remove_dir_all(&base);
    }

    /// An install whose folder was renamed by the installer still counts, and
    /// unrelated folders that merely contain executables never do.
    #[test]
    fn finds_renamed_folder_but_ignores_unrelated_exes() {
        let base = temp_base("renamed");
        let other = base.join("SomeOtherTool");
        fs::create_dir_all(&other).expect("create dir");
        fs::write(other.join("tool.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), None);

        let dir = base.join("Programs").join("Star Desktop 0.20.2");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Uninstall Star Desktop.exe"), b"x").expect("write");
        assert_eq!(
            find_desktop_dir_in(&base),
            None,
            "uninstaller is not the app"
        );
        fs::write(dir.join("Star Desktop.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), Some(dir));
        let _ = fs::remove_dir_all(&base);
    }

    /// A folder that only matches the old product name is not our install.
    #[test]
    fn ignores_a_legacy_paseo_folder_as_the_current_app() {
        let base = temp_base("legacy");
        let dir = base.join("Programs").join("Paseo");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Paseo.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), None);
        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn ps_single_quotes_are_escaped() {
        assert_eq!(ps_quote("o'clock"), "o''clock");
        assert_eq!(ps_quote("plain"), "plain");
    }
}
