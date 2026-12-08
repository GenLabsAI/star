//! Star Desktop bootstrap: keep Paseo installed as Star's desktop app without
//! clicks, and keep Star wired into it as an ACP provider.
//!
//! The GUI is Paseo (upstream `getpaseo/paseo`, an Electron app around the
//! same daemon and web UI). Star is not part of its source: it is one ACP
//! provider in Paseo's config, which both Paseo clients (the desktop app and
//! the web UI the daemon serves) read. `star paseo` writes that entry, so the
//! app lists Star next to its own providers.
//!
//! Runs on a background thread at startup. It never blocks the core and never
//! fails the launch. Installs are per-user (no admin needed) and version-tracked
//! with a marker file, so a present, current install costs one fast GitHub API
//! call and nothing else.
//!
//! Everything here is silent. By the time the network round-trip finishes the
//! Go core owns the screen, so a message printed now would land on top of the
//! running UI. Progress and errors are appended to `~/bin/desktop.log`, which is
//! where to look when the desktop app does not show up.
//!
//! Per-OS strategy (silent, no elevation):
//!
//! - Windows: the NSIS `Paseo-Setup-<version>-<arch>.exe` with `/S`, falling
//!   back to `msiexec /qn` per-user for `.msi`. The installer picks its own
//!   directory (electron-builder's per-user default is
//!   `%LOCALAPPDATA%\Programs\<productName>`), so the result is found by
//!   probing for the executable rather than assumed. The launcher also owns the
//!   Start Menu shortcuts itself, since silent installs do not reliably leave
//!   one behind: Paseo's own entry, plus the `Star Desktop` entry users click.
//!   A `Star Desktop` link left by an older install that pointed at the acp-ui
//!   build is repaired in place.
//! - macOS: `.dmg` mounted and copied straight into `~/Applications` (Paseo
//!   publishes no `.app.tar.gz`).
//! - Linux: `.AppImage` saved executable into `~/bin` plus a best-effort
//!   `.desktop` entry. (A `.deb` needs root, so it is never attempted.)

use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};

use crate::update;

/// Marker file recording the installed desktop version (a release tag).
const MARKER_FILE: &str = "desktop-version";
/// Silent setup log, next to the marker. Never printed to the terminal.
const LOG_FILE: &str = "desktop.log";
/// The desktop app is Paseo, so its installers come from Paseo's releases
/// rather than Star's own (which only carry `star` and `star-core`).
const DESKTOP_RELEASE_LATEST: &str = "https://api.github.com/repos/getpaseo/paseo/releases/latest";
const APP_NAME: &str = "Paseo";
/// The Start Menu name users know. Star used to ship the acp-ui app under
/// this name, so an old install's link carries it too.
const SHORTCUT_NAME: &str = "Star Desktop";
/// Path fragments that prove a shortcut points at the old acp-ui build Star
/// used to install as "Star Desktop".
const OLD_DESKTOP_TOKENS: &[&str] = &["acp-ui", "acp_ui", "acpui"];
/// The old build's product name. Star's app is Paseo, so a binary called this
/// is never the app the launcher installs.
const OLD_DESKTOP_EXE: &str = "star desktop";

/// Kick off the desktop ensure on a background thread. Never blocks.
pub fn ensure_desktop_async() {
    std::thread::spawn(|| {
        let install_dir = update::install_dir();
        if let Err(error) = ensure_desktop() {
            log_line(&install_dir, &format!("star desktop: {error}"));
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

fn ensure_desktop() -> Result<(), String> {
    let install_dir = update::install_dir();
    // Wiring Star in is local, cheap and independent of Paseo's releases, so
    // it runs first: a release lookup that fails (offline, a rate limit) or
    // an install that fails must never leave a working desktop app without
    // Star. Its own failure is logged rather than returned, so it cannot hold
    // up the install either.
    if let Err(error) = ensure_star_provider(&install_dir) {
        log_line(&install_dir, &format!("star desktop: {error}"));
    }
    let (tag, asset_name, asset_url) = latest_desktop_asset()?;
    if marker_version(&install_dir).as_deref() != Some(tag.as_str())
        || !install_present(&install_dir)
    {
        log_line(
            &install_dir,
            &format!("setting up Star Desktop (Paseo) {tag}"),
        );
        install_asset(&install_dir, &asset_name, &asset_url)?;
        write_marker(&install_dir, &tag)?;
        log_line(
            &install_dir,
            &format!("Star Desktop (Paseo) {tag} is ready"),
        );
    }
    // The silent NSIS install does not reliably leave a Start Menu entry,
    // so the launcher owns the shortcuts itself. Cheap once they exist: a
    // file-exists check plus a read of the link target per launch.
    #[cfg(target_os = "windows")]
    ensure_windows_shortcut(&install_dir)?;
    Ok(())
}

/// Find the best desktop installer asset in the latest Paseo release.
/// Returns `(tag, asset name, download url)`.
fn latest_desktop_asset() -> Result<(String, String, String), String> {
    let body: String = update::retry(|| {
        let resp = update::request(DESKTOP_RELEASE_LATEST)?;
        resp.into_body()
            .read_to_string()
            .map_err(|e| format!("could not read release metadata: {e}"))
    })?;
    pick_asset(&body, asset_suffixes()).ok_or_else(|| {
        "latest release has no desktop installer asset for this platform".to_string()
    })
}

/// Preferred asset filename suffixes, best first, for this platform.
/// Paseo's Windows installers are `Paseo-Setup-<version>-x64.exe` and
/// `-arm64.exe`, so the arch is what the suffix pins; `pick_asset_for_arch`
/// then keeps only this machine's build. `.msi` stays as a fallback in case a
/// release ships one instead.
#[cfg(target_os = "windows")]
fn asset_suffixes() -> &'static [&'static str] {
    &["-x64.exe", "-arm64.exe", ".msi"]
}

/// Paseo publishes `.dmg` images only; `install_mac_app` also accepts an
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
            let rest = url.split_once("/download/")?.1;
            let tag = rest.split('/').next()?;
            if update::safe_version(tag) {
                return Some((tag.to_string(), name.clone(), url.clone()));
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
        install_dir.join("paseo.AppImage").is_file()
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
/// `Paseo*` folder one level down. Guessing wrong here is what makes the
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
            if !path.is_dir() || !name.contains("paseo") || named.contains(&path) {
                continue;
            }
            if desktop_exe_in(&path).is_some() {
                return Some(path);
            }
        }
    }
    None
}

/// The desktop executable inside `dir`, if that folder is a Paseo install:
/// `<App>.exe` preferred, else any non-uninstaller `.exe` carrying the
/// product's name. A folder with only unrelated executables is not one.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn desktop_exe_in(dir: &Path) -> Option<PathBuf> {
    let wanted = format!("{APP_NAME}.exe").to_lowercase();
    let product = APP_NAME.to_lowercase();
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

/// A manually installed copy still counts: any `*Paseo*.app` in the usual
/// places means the user already has the desktop app.
#[cfg(target_os = "macos")]
fn any_star_app() -> bool {
    for dir in [applications_dir(), PathBuf::from("/Applications")] {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let name = entry.file_name().to_string_lossy().to_lowercase();
            if name.contains("paseo") && name.ends_with(".app") && entry.path().is_dir() {
                return true;
            }
        }
    }
    false
}

/// Download the asset and install it with no prompts and no elevation.
fn install_asset(install_dir: &Path, asset_name: &str, asset_url: &str) -> Result<(), String> {
    let bytes = update::download(asset_url)?;
    if bytes.is_empty() {
        return Err("desktop download returned no data".to_string());
    }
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
    let staging = std::env::temp_dir().join(format!("paseo-setup-{}.exe", std::process::id()));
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
            "desktop installer finished but no Paseo app was found in {}",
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
    let staging = std::env::temp_dir().join(format!("paseo-{}.msi", std::process::id()));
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

/// Make sure the desktop app is in the Start Menu under both names.
///
/// The silent NSIS install does not reliably create a Start Menu entry, so
/// the launcher owns Paseo's own entry:
/// `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Paseo\Paseo.lnk`.
/// Creating it is idempotent. An MSI install that already left its own
/// shortcut behind is left alone.
///
/// The entry users click is `Star Desktop`. An install from before Star
/// switched to Paseo left that link pointing at the old acp-ui app, so this
/// repairs it in place: only a link that proves to be the old app, or that
/// points at a path that no longer exists, is rewritten. A link the user
/// aimed at something else is never touched.
#[cfg(target_os = "windows")]
fn ensure_windows_shortcut(install_dir: &Path) -> Result<(), String> {
    let appdata = std::env::var_os("APPDATA")
        .filter(|value| !value.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| "could not locate the app-data directory".to_string())?;
    let dir = find_desktop_dir()
        .ok_or_else(|| "desktop app folder has no executable to link".to_string())?;
    let target = pick_main_exe(&dir, APP_NAME)
        .ok_or_else(|| "desktop app folder has no executable to link".to_string())?;

    let paseo_link = start_menu_link_in(&appdata);
    if !paseo_link.is_file() {
        create_link_parent(&paseo_link)?;
        create_shortcut(&paseo_link, &target, &dir)?;
    }

    let programs = start_menu_programs_in(&appdata);
    let mut links = star_desktop_links_in(&programs);
    if links.is_empty() {
        let link = star_desktop_link_in(&appdata);
        create_link_parent(&link)?;
        create_shortcut(&link, &target, &dir)?;
        log_line(
            install_dir,
            &format!(
                "Star Desktop: created the Start Menu shortcut at {}",
                link.display()
            ),
        );
        links.push(link);
    }
    for link in links {
        let existing = read_shortcut_target(&link).map(|path| path.to_string_lossy().to_string());
        let exists = existing
            .as_deref()
            .is_some_and(|path| Path::new(path).is_file());
        match shortcut_action(existing.as_deref(), exists, &target) {
            ShortcutAction::Keep => {}
            ShortcutAction::Leave => log_line(
                install_dir,
                &format!(
                    "Star Desktop: left {} alone, its target is not the old app",
                    link.display()
                ),
            ),
            ShortcutAction::Repair => {
                create_shortcut(&link, &target, &dir)?;
                log_line(
                    install_dir,
                    &format!(
                        "Star Desktop: repaired {} to point at {}",
                        link.display(),
                        target.display()
                    ),
                );
            }
        }
    }
    Ok(())
}

/// Make the folder a link lives in.
#[cfg(target_os = "windows")]
fn create_link_parent(link: &Path) -> Result<(), String> {
    if let Some(parent) = link.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("could not create the Start Menu folder: {e}"))?;
    }
    Ok(())
}

/// Read the target of an existing `.lnk` through the Windows shell object.
/// Returns `None` for a link that cannot be read, which is never rewritten.
#[cfg(target_os = "windows")]
fn read_shortcut_target(link: &Path) -> Option<PathBuf> {
    let script = format!(
        "$ws = New-Object -ComObject WScript.Shell; \
         $sc = $ws.CreateShortcut('{}'); $sc.TargetPath",
        ps_quote(&link.to_string_lossy()),
    );
    let output = std::process::Command::new("powershell")
        .args(["-NoProfile", "-NonInteractive", "-Command", &script])
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    let raw = String::from_utf8_lossy(&output.stdout);
    let target = raw.trim();
    if target.is_empty() {
        None
    } else {
        Some(PathBuf::from(target))
    }
}

/// The Start Menu `Programs` folder under an app-data dir.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn start_menu_programs_in(appdata: &Path) -> PathBuf {
    appdata
        .join("Microsoft")
        .join("Windows")
        .join("Start Menu")
        .join("Programs")
}

/// Join Paseo's own Start Menu link path under an app-data dir. Pure for
/// tests; the only caller fills in `%APPDATA%`.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn start_menu_link_in(appdata: &Path) -> PathBuf {
    start_menu_programs_in(appdata)
        .join(APP_NAME)
        .join(format!("{APP_NAME}.lnk"))
}

/// Join the `Star Desktop` link path under an app-data dir: at the top of the
/// Start Menu `Programs` folder, where the old acp-ui install put it.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn star_desktop_link_in(appdata: &Path) -> PathBuf {
    start_menu_programs_in(appdata).join(format!("{SHORTCUT_NAME}.lnk"))
}

/// Every existing `Star Desktop.lnk` in the Start Menu: at the top of
/// `Programs` or one folder down, both of which the old installers used.
/// Found links are repaired in place rather than duplicated.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn star_desktop_links_in(programs: &Path) -> Vec<PathBuf> {
    let file = format!("{SHORTCUT_NAME}.lnk");
    let mut found = Vec::new();
    let Ok(entries) = fs::read_dir(programs) else {
        return found;
    };
    for entry in entries.flatten() {
        let path = entry.path();
        if path.is_file() {
            let is_link = path
                .file_name()
                .is_some_and(|name| name.to_string_lossy().eq_ignore_ascii_case(&file));
            if is_link {
                found.push(path);
            }
            continue;
        }
        let nested = path.join(&file);
        if nested.is_file() {
            found.push(nested);
        }
    }
    found
}

/// Does this shortcut target prove it is the old acp-ui build? The old app
/// was upstream `formulahendry/acp-ui` rebranded to product name
/// "Star Desktop", so its path names acp-ui or its binary is
/// `Star Desktop.exe`. The app Star installs now is Paseo, so none of these
/// can match it.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn is_old_acp_ui_target(target: &str) -> bool {
    let lowered = target.to_lowercase().replace('/', "\\");
    if OLD_DESKTOP_TOKENS
        .iter()
        .any(|token| lowered.contains(token))
    {
        return true;
    }
    // Normalize separators first: the host running this test is not always
    // Windows, and `Path` only splits on the host's separator.
    let normalized = target.replace('\\', "/");
    Path::new(&normalized)
        .file_stem()
        .is_some_and(|stem| stem.to_string_lossy().to_lowercase() == OLD_DESKTOP_EXE)
}

/// What to do with a `Star Desktop` link that already exists.
#[cfg(any(target_os = "windows", test))]
#[derive(Debug, PartialEq, Eq)]
enum ShortcutAction {
    /// It already points at the installed app.
    Keep,
    /// It points at the old acp-ui app, or at a path that is gone.
    Repair,
    /// It points at something else, which is the user's choice.
    Leave,
}

/// Decide from the link's current target. An unreadable link is left alone:
/// nothing proves it is ours. A readable link is repaired only when it is the
/// old app or its target no longer exists.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn shortcut_action(existing: Option<&str>, existing_exists: bool, wanted: &Path) -> ShortcutAction {
    let Some(existing) = existing else {
        return ShortcutAction::Leave;
    };
    if same_target(existing, wanted) {
        return ShortcutAction::Keep;
    }
    if is_old_acp_ui_target(existing) || !existing_exists {
        return ShortcutAction::Repair;
    }
    ShortcutAction::Leave
}

/// Windows paths are case- and separator-insensitive.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn same_target(existing: &str, wanted: &Path) -> bool {
    let normalize = |value: &str| value.replace('/', "\\").to_lowercase();
    normalize(existing) == normalize(&wanted.to_string_lossy())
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
    let staging = std::env::temp_dir().join(format!("paseo-{}.dmg", std::process::id()));
    fs::write(&staging, dmg_bytes)
        .map_err(|e| format!("could not stage the desktop installer: {e}"))?;
    let mount = PathBuf::from(format!("/tmp/paseo-mnt-{}", std::process::id()));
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
#[cfg(target_os = "linux")]
fn install_appimage(install_dir: &Path, bytes: &[u8]) -> Result<(), String> {
    use std::os::unix::fs::PermissionsExt;
    fs::create_dir_all(install_dir)
        .map_err(|e| format!("could not create install directory: {e}"))?;
    let dest = install_dir.join("paseo.AppImage");
    fs::write(&dest, bytes).map_err(|e| format!("could not save the desktop app: {e}"))?;
    fs::set_permissions(&dest, fs::Permissions::from_mode(0o755))
        .map_err(|e| format!("could not make the desktop app executable: {e}"))?;
    // Best effort: show up in app menus. A missing entry never fails setup.
    let apps_dir = update::home_dir().join(".local/share/applications");
    if fs::create_dir_all(&apps_dir).is_ok() {
        let entry = format!(
            "[Desktop Entry]\nType=Application\nName={APP_NAME}\nExec={}\nTerminal=false\nCategories=Development;\n",
            dest.to_string_lossy()
        );
        let _ = fs::write(apps_dir.join("paseo.desktop"), entry);
    }
    Ok(())
}

/// Register Star as an ACP provider in Paseo's config, so Paseo lists Star
/// next to its own providers on first start.
///
/// The core owns that merge (`star paseo`) rather than repeating the JSON
/// surgery here: it is tested, it preserves every other key, and a change to
/// Paseo's config format does not need a launcher release. The entry names
/// the launcher by its absolute path, so Paseo can spawn Star from a GUI
/// session whose PATH does not carry the install directory.
fn ensure_star_provider(install_dir: &Path) -> Result<(), String> {
    let core = update::find_core_in(install_dir);
    if !core.is_file() {
        return Err("Star is not wired into Paseo: the core is missing".to_string());
    }
    // The core cannot see this executable when it runs, and the launcher is
    // not always next to the core (a release archive extracted outside
    // ~/bin), so its own path is passed along: Paseo is given an absolute
    // path no matter where the launcher runs from.
    let launcher = std::env::current_exe().unwrap_or_default();
    let status = std::process::Command::new(&core)
        .arg("paseo")
        .env("STAR_LAUNCHER_PATH", &launcher)
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .status()
        .map_err(|e| format!("could not wire Star into Paseo: {e}"))?;
    if !status.success() {
        return Err("could not wire Star into Paseo; run `star paseo` to see why".to_string());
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

    /// The real v0.18.2 asset names, from Paseo's releases.
    const RELEASE_JSON: &str = r#"{
        "tag_name": "v0.18.2",
        "assets": [
            {"name": "Paseo-Setup-0.18.2-x64.exe",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-Setup-0.18.2-x64.exe"},
            {"name": "Paseo-Setup-0.18.2-arm64.exe",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-Setup-0.18.2-arm64.exe"},
            {"name": "Paseo-0.18.2-arm64.dmg",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-0.18.2-arm64.dmg"},
            {"name": "Paseo-0.18.2-x64.dmg",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-0.18.2-x64.dmg"},
            {"name": "Paseo-x86_64.AppImage",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-x86_64.AppImage"},
            {"name": "Paseo-0.18.2-amd64.deb",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-0.18.2-amd64.deb"},
            {"name": "Paseo-0.18.2-x86_64.rpm",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-0.18.2-x86_64.rpm"},
            {"name": "paseo-v0.18.2-android.apk",
             "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/paseo-v0.18.2-android.apk"}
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
        assert_eq!(picked.0, "v0.18.2");
        assert!(picked.1.ends_with("-x64.exe"), "picked {}", picked.1);
        assert!(picked.2.contains("/download/v0.18.2/"));
    }

    #[test]
    fn prefers_dmg_on_macos() {
        let picked = pick_asset_for_arch(
            RELEASE_JSON,
            &[".dmg", ".app.tar.gz"],
            &["aarch64", "arm64"],
        )
        .expect("pick macos asset");
        assert_eq!(picked.0, "v0.18.2");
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
        assert_eq!(picked.0, "v0.18.2");
        assert!(picked.1.to_lowercase().ends_with(".appimage"));
    }

    #[test]
    fn keeps_msi_as_a_fallback() {
        // No NSIS uploader ran: the MSI is still a valid pick.
        const BODY: &str = r#"{
            "assets": [
                {"name": "Paseo_0.18.2_x64_en-US.msi",
                 "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo_0.18.2_x64_en-US.msi"}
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
                {"name": "Paseo-Setup-0.18.2-arm64.exe",
                 "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-Setup-0.18.2-arm64.exe"},
                {"name": "Paseo-Setup-0.18.2-x64.exe",
                 "browser_download_url": "https://github.com/getpaseo/paseo/releases/download/v0.18.2/Paseo-Setup-0.18.2-x64.exe"}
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
        assert!(name_matches_arch("Paseo.AppImage", &["amd64"]));
        assert!(name_matches_arch("Paseo_x64-setup.exe", &["x64"]));
        assert!(!name_matches_arch("Paseo_aarch64.dmg", &["x64"]));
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
        fs::write(dir.join("Uninstall Paseo.exe"), b"x").expect("write");
        fs::write(dir.join("readme.txt"), b"x").expect("write");
        assert!(pick_main_exe(&dir, "Paseo").is_none());
        fs::write(dir.join("Paseo.exe"), b"x").expect("write");
        assert_eq!(pick_main_exe(&dir, "Paseo"), Some(dir.join("Paseo.exe")));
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
                .join("Paseo")
                .join("Paseo.lnk")
        );
    }

    /// The link users click must be called "Star Desktop", at the top of the
    /// Start Menu `Programs` folder where the old acp-ui install put it.
    #[test]
    fn star_desktop_link_is_named_and_placed_for_users() {
        let base = Path::new("AppData");
        let link = star_desktop_link_in(base);
        assert_eq!(link.file_name().unwrap(), "Star Desktop.lnk");
        assert_eq!(link, start_menu_programs_in(base).join("Star Desktop.lnk"));
    }

    /// An old install's link is found wherever it sits, so it is repaired
    /// instead of duplicated. Unrelated links and folders are ignored.
    #[test]
    fn finds_existing_star_desktop_links_in_both_layouts() {
        let base = temp_base("links");
        let programs = start_menu_programs_in(&base);
        let top = programs.join("Star Desktop.lnk");
        fs::create_dir_all(&programs).expect("create programs");
        fs::write(&top, b"x").expect("write top-level link");
        assert_eq!(star_desktop_links_in(&programs), vec![top.clone()]);

        let nested_dir = programs.join("Star Desktop");
        fs::create_dir_all(&nested_dir).expect("create folder");
        let nested = nested_dir.join("Star Desktop.lnk");
        fs::write(&nested, b"x").expect("write nested link");
        let found = star_desktop_links_in(&programs);
        assert!(
            found.contains(&top) && found.contains(&nested),
            "found {found:?}"
        );

        fs::write(programs.join("Paseo.lnk"), b"x").expect("write other link");
        assert_eq!(star_desktop_links_in(&programs).len(), 2);
        let _ = fs::remove_dir_all(&base);
    }

    /// The old app is provably identified, and the installed app never is.
    #[test]
    fn recognises_only_the_old_acp_ui_target() {
        assert!(is_old_acp_ui_target(
            r"C:\Users\me\AppData\Local\Programs\acp-ui\acp-ui.exe"
        ));
        assert!(is_old_acp_ui_target(
            r"C:\Users\me\AppData\Local\Programs\Star Desktop\Star Desktop.exe"
        ));
        assert!(is_old_acp_ui_target(
            r"C:\Users\me\AppData\Local\acp_ui\app.exe"
        ));
        assert!(!is_old_acp_ui_target(
            r"C:\Users\me\AppData\Local\Programs\Paseo\Paseo.exe"
        ));
        assert!(!is_old_acp_ui_target(r"C:\Users\me\bin\star.exe"));
        assert!(!is_old_acp_ui_target(r"C:\Program Files\Other\MyApp.exe"));
    }

    /// A link that already points at the installed app is never rewritten.
    #[test]
    fn keeps_a_link_that_already_points_at_the_app() {
        let wanted = Path::new(r"C:\Users\me\AppData\Local\Programs\Paseo\Paseo.exe");
        assert_eq!(
            shortcut_action(Some(&wanted.to_string_lossy()), true, wanted),
            ShortcutAction::Keep
        );
        assert_eq!(
            shortcut_action(
                Some(r"c:/users/me/appdata/local/programs/paseo/paseo.exe"),
                true,
                wanted
            ),
            ShortcutAction::Keep
        );
    }

    /// Only a proven old target, a vanished target, or an empty link is
    /// rewritten; a link the user aimed at a working program is not.
    #[test]
    fn repairs_old_or_missing_targets_but_never_a_users_choice() {
        let wanted = Path::new(r"C:\Users\me\AppData\Local\Programs\Paseo\Paseo.exe");
        assert_eq!(
            shortcut_action(
                Some(r"C:\Users\me\AppData\Local\Programs\acp-ui\acp-ui.exe"),
                true,
                wanted
            ),
            ShortcutAction::Repair
        );
        assert_eq!(
            shortcut_action(Some(r"D:\gone\Star Desktop.exe"), false, wanted),
            ShortcutAction::Repair
        );
        assert_eq!(
            shortcut_action(Some(r"C:\Tools\chosen\chosen.exe"), false, wanted),
            ShortcutAction::Repair
        );
        assert_eq!(
            shortcut_action(Some(r"C:\Tools\chosen\chosen.exe"), true, wanted),
            ShortcutAction::Leave
        );
        assert_eq!(shortcut_action(None, false, wanted), ShortcutAction::Leave);
    }

    /// The `Star Desktop` target is the app Star installs, even when an old
    /// leftover executable sits next to it.
    #[test]
    fn star_desktop_target_is_the_installed_app() {
        let dir = temp_base("shortcut-target");
        fs::write(dir.join("Star Desktop.exe"), b"x").expect("write old exe");
        fs::write(dir.join("Uninstall Paseo.exe"), b"x").expect("write uninstaller");
        fs::write(dir.join("Paseo.exe"), b"x").expect("write app");
        assert_eq!(pick_main_exe(&dir, APP_NAME), Some(dir.join("Paseo.exe")));
        let _ = fs::remove_dir_all(&dir);
    }

    /// electron-builder's per-user install lands in
    /// `%LOCALAPPDATA%\Programs\<productName>`. Missing that made the
    /// launcher report a successful install as "app is not where expected"
    /// forever.
    #[test]
    fn finds_app_in_programs_default_folder() {
        let base = temp_base("programs-default");
        let dir = base.join("Programs").join("Paseo");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Paseo.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), Some(dir));
        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn finds_app_installed_directly_under_app_data() {
        // An older or unusual install can still put the folder here.
        let base = temp_base("flat");
        let dir = base.join("Paseo");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Paseo.exe"), b"x").expect("write");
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

        let dir = base.join("Programs").join("Paseo 0.18.2");
        fs::create_dir_all(&dir).expect("create dir");
        fs::write(dir.join("Uninstall Paseo.exe"), b"x").expect("write");
        assert_eq!(
            find_desktop_dir_in(&base),
            None,
            "uninstaller is not the app"
        );
        fs::write(dir.join("Paseo.exe"), b"x").expect("write");
        assert_eq!(find_desktop_dir_in(&base), Some(dir));
        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn ps_single_quotes_are_escaped() {
        assert_eq!(ps_quote("o'clock"), "o''clock");
        assert_eq!(ps_quote("plain"), "plain");
    }
}
