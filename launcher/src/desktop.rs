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
//!   behind: one link at
//!   `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Star Desktop.lnk`, the
//!   same path and name the installer uses, so the two never add up to two
//!   entries.
//! - macOS: `.dmg` mounted and copied straight into `~/Applications` (our
//!   release publishes no `.app.tar.gz`).
//! - Linux: `.AppImage` saved executable into `~/bin` plus a best-effort
//!   `.desktop` entry. (A `.deb` needs root, so it is never attempted.)
//!
//! The app used to be installed from Paseo's releases under the Paseo name.
//! That install is removed once per machine, and the removal runs before the
//! release lookup: a feed with no desktop installer must not leave an old Paseo
//! shortcut behind. An install this launcher cannot prove it made is left alone
//! and logged.
//!
//! When nothing is installed, the install is followed by a launch of Star
//! Desktop, so `star` on a fresh machine ends with the app open. Set
//! `STAR_DESKTOP_INSTALLER` to an installer file to install that file instead
//! of a release asset; it is the path for a hand-built Star Desktop while no
//! release publishes one.

use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU8, Ordering};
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
/// launcher and core they belong to.
const DESKTOP_RELEASE_LATEST: &str = "https://api.github.com/repos/GenLabsAI/star/releases/latest";
const APP_NAME: &str = "Star Desktop";
/// The name of the app this one replaces.
const LEGACY_APP_NAME: &str = "Paseo";
/// Marker recorded when the installer came from a local file rather than a
/// release.
const LOCAL_TAG: &str = "local";
/// Set to an installer's path to install that file instead of a release asset.
const LOCAL_INSTALLER_ENV: &str = "STAR_DESKTOP_INSTALLER";

/// One-line results from the background install, waiting for the terminal.
static MESSAGES: OnceLock<Mutex<Vec<String>>> = OnceLock::new();

/// What the background setup is doing while it writes files.
const SETUP_IDLE: u8 = 0;
const SETUP_INSTALL: u8 = 1;
const SETUP_UPDATE: u8 = 2;

/// Non-zero while an install or update is writing files.
static INSTALLING: AtomicU8 = AtomicU8::new(SETUP_IDLE);

/// Clears the installing flag however the install ends, including an early
/// return.
struct Installing;

impl Installing {
    fn begin(update: bool) -> Self {
        let state = if update {
            SETUP_UPDATE
        } else {
            SETUP_INSTALL
        };
        INSTALLING.store(state, Ordering::SeqCst);
        Installing
    }
}

impl Drop for Installing {
    fn drop(&mut self) {
        INSTALLING.store(SETUP_IDLE, Ordering::SeqCst);
    }
}

/// Did the launcher exit while an install or update was still writing files?
///
/// The background thread dies with the process, so a short-lived launch can
/// end mid-setup. The next start tries again.
pub fn install_interrupted() -> bool {
    INSTALLING.load(Ordering::SeqCst) != SETUP_IDLE
}

/// Did the launcher exit while replacing an existing desktop install?
///
/// A first-time install interrupted by a short launch is normal: nothing was
/// there to break, and the next start tries again. Only an interrupted update
/// of a present app deserves a message on the way out.
pub fn update_interrupted() -> bool {
    INSTALLING.load(Ordering::SeqCst) == SETUP_UPDATE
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

/// What the ensure did to the desktop app, for the one-line report.
enum Change {
    /// There was no app and now there is one.
    Installed(String),
    /// There was an older app and it was replaced.
    Updated(String),
}

/// The manual command that finishes a failed auto-install or update.
pub const MANUAL_COMMAND: &str = "star desktop --install";

/// Did the arguments ask for a manual desktop install or update?
///
/// `star desktop --install` and `star desktop --update` (or the words
/// `install` / `update` without dashes) do the same one-step install.
pub fn is_manual_command(args: &[String]) -> bool {
    matches!(
        args,
        [first, second, ..]
            if first == "desktop"
                && matches!(second.as_str(), "--install" | "install" | "--update" | "update")
    )
}

/// `star desktop --install`: install or update Star Desktop by hand, print
/// one plain line, and exit before the splash or the core starts.
///
/// Returns the exit code when the arguments ask for it.
pub fn manual_command(args: &[String]) -> Option<i32> {
    if !is_manual_command(args) {
        return None;
    }
    match manual_install() {
        Ok(message) => {
            println!("  {message}");
            Some(0)
        }
        Err(error) => {
            eprintln!("  Star Desktop setup failed: {error}");
            eprintln!("  See {} for details.", log_file().display());
            Some(1)
        }
    }
}

/// What to do about the desktop app on this start.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Step {
    /// A current install is left exactly as it is.
    Leave,
    /// Nothing is installed: this is first-time setup, never an update.
    Install,
    /// An older install is replaced.
    Update,
}

/// Decide what this start does about the desktop app.
///
/// Missing files win over a leftover marker: a marker with no app behind it is
/// not an install, and treating it as one would leave the user with nothing.
fn step(present: bool, installed: Option<&str>, latest: &str) -> Step {
    if !present {
        Step::Install
    } else if installed == Some(latest) {
        Step::Leave
    } else {
        Step::Update
    }
}

/// Where the installer for this start comes from.
struct DesktopAsset {
    /// The release tag, or [`LOCAL_TAG`] for a hand-built installer.
    tag: String,
    /// The installer's file name, which picks the install path.
    name: String,
    source: AssetSource,
}

enum AssetSource {
    /// A download URL from this repository's release feed.
    Release(String),
    /// A file the user pointed at.
    Local(PathBuf),
}

impl DesktopAsset {
    fn release(tag: String, name: String, url: String) -> Self {
        Self {
            tag,
            name,
            source: AssetSource::Release(url),
        }
    }

    fn local(path: PathBuf) -> Self {
        let name = path
            .file_name()
            .map(|name| name.to_string_lossy().to_string())
            .unwrap_or_default();
        Self {
            tag: LOCAL_TAG.to_string(),
            name,
            source: AssetSource::Local(path),
        }
    }

    fn bytes(&self) -> Result<Vec<u8>, String> {
        match &self.source {
            AssetSource::Release(url) => update::download(url),
            AssetSource::Local(path) => {
                fs::read(path).map_err(|e| format!("could not read {}: {e}", path.display()))
            }
        }
    }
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
                    format!(
                        "Star Desktop setup failed: {error}. Run `{MANUAL_COMMAND}` to try again by hand."
                    ),
                );
            }
        }
    });
}

/// Install or update Star Desktop in one step, by hand.
///
/// Runs the same checks and installer as the startup path, but ignores
/// `--auto-update off`: the user asked for this explicitly. It never opens
/// the app, so the caller can print the result and exit.
pub fn manual_install() -> Result<String, String> {
    let install_dir = update::install_dir();
    ensure_star_provider_logged(&install_dir);
    remove_legacy_install(&install_dir)?;
    remove_legacy_leftovers(&install_dir);

    let present = install_present(&install_dir);
    let Some(asset) = latest_desktop_asset(&install_dir)? else {
        return Err(format!(
            "the latest Star release has no Star Desktop installer yet, so {APP_NAME} cannot be installed"
        ));
    };
    let installed = marker_version(&install_dir);
    let action = manual_step(
        present,
        installed.as_deref(),
        matches!(asset.source, AssetSource::Local(_)),
        &asset.tag,
    );
    if action == Step::Leave {
        #[cfg(target_os = "windows")]
        ensure_windows_shortcut()?;
        let message = format!("Star Desktop is already up to date ({}).", asset.tag);
        log_line(&install_dir, &message);
        return Ok(message);
    }

    install_desktop_asset(&install_dir, &asset, action == Step::Update)?;
    let message = match action {
        Step::Install => format!(
            "Star Desktop installed ({}). Open it from the Start Menu.",
            asset.tag
        ),
        _ => format!("Star Desktop updated to {}.", asset.tag),
    };
    log_line(&install_dir, &message);
    Ok(message)
}

/// Decide what a manual install does.
///
/// A local installer file is an explicit choice to install that file again,
/// even when its marker tag matches. A release asset behaves like startup:
/// install when missing, update when older, leave alone when current.
fn manual_step(present: bool, installed: Option<&str>, local: bool, tag: &str) -> Step {
    if local && present {
        Step::Update
    } else {
        step(present, installed, tag)
    }
}

/// Wire Star into the app config, logging a failure instead of stopping the
/// setup.
fn ensure_star_provider_logged(install_dir: &Path) {
    if let Err(error) = ensure_star_provider(install_dir) {
        log_line(install_dir, &format!("star desktop: {error}"));
    }
}

/// Download and run one picked installer, then record the version and repair
/// the Start Menu entry. Shared by the startup path and the manual command.
fn install_desktop_asset(
    install_dir: &Path,
    asset: &DesktopAsset,
    update: bool,
) -> Result<(), String> {
    log_line(
        install_dir,
        &format!("setting up Star Desktop {}", asset.tag),
    );
    // Held across the install so an exit mid-update is reported rather than
    // passed off as "nothing to do".
    let _installing = Installing::begin(update);
    install_asset(install_dir, &asset.name, &asset.bytes()?)?;
    write_marker(install_dir, &asset.tag)?;
    remove_legacy_leftovers(install_dir);
    log_line(install_dir, &format!("Star Desktop {} is ready", asset.tag));
    if legacy_desktop_present() {
        log_line(
            install_dir,
            "an old desktop app is still installed beside Star Desktop",
        );
    }
    #[cfg(target_os = "windows")]
    ensure_windows_shortcut()?;
    Ok(())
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
    // Wiring Star in is local, cheap and independent of the releases, so it
    // runs first: a release lookup that fails (offline, a rate limit) or an
    // install that fails must never leave a working desktop app without Star.
    // Its own failure is logged rather than returned, so it cannot hold up the
    // install either.
    ensure_star_provider_logged(install_dir);

    // One app, one shortcut: remove the app installed before the white-label
    // first, and before any network work. While this ran after the release
    // lookup, a feed with no desktop installer made the lookup fail and left
    // the old Paseo app and its Start Menu entry in place. A failure here stops
    // the setup, so two daemons never fight for the same port.
    remove_legacy_install(install_dir)?;
    remove_legacy_leftovers(install_dir);

    let present = install_present(install_dir);

    // With auto-update off, a present app is left exactly as it is, but a
    // missing one is still installed: first-time setup is not an update.
    if present && update::auto_update_disabled(install_dir) {
        #[cfg(target_os = "windows")]
        ensure_windows_shortcut()?;
        return Ok(None);
    }

    let Some(asset) = latest_desktop_asset(install_dir)? else {
        // A release with no desktop installer is not a failure when an app is
        // already on disk: keep that app and say so in the log.
        log_line(
            install_dir,
            "the latest release has no Star Desktop installer; keeping the installed app",
        );
        if present {
            #[cfg(target_os = "windows")]
            ensure_windows_shortcut()?;
            return Ok(None);
        }
        return Err(format!(
            "the latest Star release has no Star Desktop installer yet, so {APP_NAME} cannot be installed"
        ));
    };

    let installed = marker_version(install_dir);
    let action = step(present, installed.as_deref(), &asset.tag);
    if action == Step::Leave {
        // Cheap once it exists: a single file-exists check on this thread.
        #[cfg(target_os = "windows")]
        ensure_windows_shortcut()?;
        return Ok(None);
    }

    install_desktop_asset(install_dir, &asset, action == Step::Update)?;

    match action {
        Step::Install => {
            // First-time setup: open the app, so `star` on a machine with no
            // desktop app ends with Star Desktop on screen instead of a note.
            match launch_desktop() {
                Ok(()) => report(install_dir, "Star Desktop is open.".to_string()),
                Err(error) => report(
                    install_dir,
                    format!("Star Desktop could not be opened: {error}"),
                ),
            }
            Ok(Some(Change::Installed(asset.tag)))
        }
        _ => Ok(Some(Change::Updated(asset.tag))),
    }
}

/// Open the installed desktop app, without waiting for it to close.
fn launch_desktop() -> Result<(), String> {
    let exe = desktop_executable()
        .ok_or_else(|| format!("no {APP_NAME} executable was found after the install"))?;
    let mut command = std::process::Command::new(&exe);
    command
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null());
    if let Some(dir) = exe.parent() {
        command.current_dir(dir);
    }
    command
        .spawn()
        .map(|_| ())
        .map_err(|e| format!("could not start {}: {e}", exe.display()))
}

/// The installed app's executable, wherever this platform keeps it.
fn desktop_executable() -> Option<PathBuf> {
    #[cfg(target_os = "windows")]
    {
        let dir = find_desktop_dir()?;
        pick_main_exe(&dir, APP_NAME)
    }
    #[cfg(target_os = "macos")]
    {
        let exe = macos_app_dir()
            .join("Contents")
            .join("MacOS")
            .join(APP_NAME);
        exe.is_file().then_some(exe)
    }
    #[cfg(target_os = "linux")]
    {
        let exe = update::install_dir().join("star-desktop.AppImage");
        exe.is_file().then_some(exe)
    }
    #[cfg(not(any(target_os = "windows", target_os = "macos", target_os = "linux")))]
    {
        None
    }
}

/// Find the installer to use for this start.
///
/// A file named by [`LOCAL_INSTALLER_ENV`] wins: it is how a hand-built Star
/// Desktop gets installed while no release publishes one. Otherwise the best
/// asset in the latest release is used; `None` means the release has no
/// installer for this platform, which is not an error on its own.
fn latest_desktop_asset(install_dir: &Path) -> Result<Option<DesktopAsset>, String> {
    if std::env::var_os(LOCAL_INSTALLER_ENV).is_some() {
        match local_installer_from(std::env::var_os(LOCAL_INSTALLER_ENV).as_deref()) {
            Some(path) => {
                log_line(
                    install_dir,
                    &format!("installing Star Desktop from {}", path.display()),
                );
                return Ok(Some(DesktopAsset::local(path)));
            }
            None => log_line(
                install_dir,
                &format!(
                    "{LOCAL_INSTALLER_ENV} does not name an installer file; using the release feed"
                ),
            ),
        }
    }
    let body: String = update::retry(|| {
        let resp = update::request(DESKTOP_RELEASE_LATEST)?;
        resp.into_body()
            .read_to_string()
            .map_err(|e| format!("could not read release metadata: {e}"))
    })?;
    Ok(pick_asset(&body, asset_suffixes())
        .map(|(tag, name, url)| DesktopAsset::release(tag, name, url)))
}

/// The installer file named by a value, when that file exists.
fn local_installer_from(value: Option<&std::ffi::OsStr>) -> Option<PathBuf> {
    let path = PathBuf::from(value?);
    path.is_file().then_some(path)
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
            if !path.is_dir() || !name.contains(&APP_NAME.to_lowercase()) || named.contains(&path) {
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

/// Install the downloaded installer with no prompts and no elevation.
fn install_asset(install_dir: &Path, asset_name: &str, bytes: &[u8]) -> Result<(), String> {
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

/// Make sure the desktop app is in the Start Menu, once.
///
/// The silent NSIS install does not reliably create a Start Menu entry, so
/// the launcher owns the shortcut itself:
/// `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Star Desktop.lnk` — the
/// same path and name the installer uses, because a second entry with the same
/// name is exactly the "two apps" the owner saw. Creating it is idempotent and
/// also repairs installs from before this step existed. Anything a previous
/// install left behind is removed first.
#[cfg(target_os = "windows")]
fn ensure_windows_shortcut() -> Result<(), String> {
    let appdata = std::env::var_os("APPDATA")
        .filter(|value| !value.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| "could not locate the app-data directory".to_string())?;
    remove_stale_start_menu_entries(&appdata);
    let link = start_menu_link_in(&appdata);
    if link.is_file() {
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
///
/// electron-builder names its link `<shortcutName>.lnk` and leaves it directly
/// in `Programs` (`menuCategory: false`), so this must be the same file: a
/// folder-shaped link beside it would be a second "Star Desktop" entry.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn start_menu_link_in(appdata: &Path) -> PathBuf {
    appdata
        .join("Microsoft")
        .join("Windows")
        .join("Start Menu")
        .join("Programs")
        .join(format!("{APP_NAME}.lnk"))
}

/// Start Menu entries that a previous install can leave behind.
///
/// The old app wrote `Paseo.lnk`; the launcher used to write
/// `Star Desktop\Star Desktop.lnk` in a folder of its own. Both are removed so
/// the menu holds one entry, with the Star Desktop name.
/// Compiled out of non-Windows builds except under test.
#[cfg(any(target_os = "windows", test))]
fn stale_start_menu_paths_in(appdata: &Path) -> Vec<PathBuf> {
    let programs = appdata
        .join("Microsoft")
        .join("Windows")
        .join("Start Menu")
        .join("Programs");
    vec![
        programs.join(format!("{LEGACY_APP_NAME}.lnk")),
        programs.join(LEGACY_APP_NAME),
        programs.join(APP_NAME).join(format!("{APP_NAME}.lnk")),
    ]
}

/// Delete every superseded Start Menu entry under an app-data dir. Best effort:
/// an entry that cannot be deleted never fails the setup.
/// Compiled out of non-Windows builds except under test, where it runs against
/// a temporary folder.
#[cfg(any(target_os = "windows", test))]
fn remove_stale_start_menu_entries(appdata: &Path) {
    for path in stale_start_menu_paths_in(appdata) {
        if path.is_dir() {
            let _ = fs::remove_dir_all(&path);
        } else {
            let _ = fs::remove_file(&path);
        }
    }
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
#[cfg(target_os = "linux")]
fn install_appimage(install_dir: &Path, bytes: &[u8]) -> Result<(), String> {
    use std::os::unix::fs::PermissionsExt;
    fs::create_dir_all(install_dir)
        .map_err(|e| format!("could not create install directory: {e}"))?;
    let dest = install_dir.join("star-desktop.AppImage");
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
        let old = LEGACY_APP_NAME.to_lowercase();
        let _ = fs::remove_file(install_dir.join(format!("{old}.AppImage")));
        let _ = fs::remove_file(
            update::home_dir()
                .join(".local/share/applications")
                .join(format!("{old}.desktop")),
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
        let _ = install_dir;
        if let Some(appdata) = std::env::var_os("APPDATA")
            .filter(|value| !value.is_empty())
            .map(PathBuf::from)
        {
            // The bare `Paseo.lnk` is a file, not a folder: removing only the
            // `Paseo` folder is what left the old entry in the Start Menu.
            remove_stale_start_menu_entries(&appdata);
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
        let old = LEGACY_APP_NAME.to_lowercase();
        update::home_dir()
            .join("bin")
            .join(format!("{old}.AppImage"))
            .is_file()
            || update::home_dir()
                .join(".local/share/applications")
                .join(format!("{old}.desktop"))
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
        assert!(!update_interrupted());
        {
            let _installing = Installing::begin(false);
            assert!(install_interrupted());
            assert!(!update_interrupted(), "a first install is not an update");
        }
        assert!(!install_interrupted(), "the flag clears on every exit path");
        {
            let _installing = Installing::begin(true);
            assert!(install_interrupted());
            assert!(update_interrupted());
        }
        assert!(!install_interrupted());
        assert!(!update_interrupted());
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
        // Built with joins so the assertion holds on any host separator; on
        // Windows this is `Programs\Star Desktop.lnk`, the same file
        // electron-builder writes, so the menu never holds two entries.
        let base = Path::new("AppData");
        let link = start_menu_link_in(base);
        assert_eq!(
            link,
            base.join("Microsoft")
                .join("Windows")
                .join("Start Menu")
                .join("Programs")
                .join("Star Desktop.lnk")
        );
    }

    /// The one name a user reads in the Start Menu, the app list and the
    /// window title. A failure here is a failure of the whole white-label.
    #[test]
    fn every_name_the_launcher_writes_says_star_desktop() {
        assert_eq!(APP_NAME, "Star Desktop");
        let base = Path::new("AppData");
        let link = start_menu_link_in(base);
        assert!(!link.to_string_lossy().to_lowercase().contains("paseo"));
        assert_eq!(
            link.file_name().and_then(|name| name.to_str()),
            Some("Star Desktop.lnk")
        );
    }

    /// The old app's Start Menu entry is the bare `Paseo.lnk` file. Removing
    /// only a `Paseo` folder left that entry in place, which is the stale
    /// "paseo" the owner still sees after the white-label.
    #[test]
    fn the_old_start_menu_entry_is_removed_as_a_file() {
        let base = Path::new("AppData");
        let stale = stale_start_menu_paths_in(base);
        let programs = base
            .join("Microsoft")
            .join("Windows")
            .join("Start Menu")
            .join("Programs");
        assert!(stale.contains(&programs.join("Paseo.lnk")));
        assert!(stale.contains(&programs.join("Paseo")));
        // The folder-shaped link this launcher used to write is a duplicate.
        assert!(stale.contains(&programs.join("Star Desktop").join("Star Desktop.lnk")));
        assert!(!stale.contains(&start_menu_link_in(base)));
    }

    /// `star desktop --install` is the one-step manual fallback, and it must
    /// not swallow the plain `star desktop` wiring command.
    #[test]
    fn manual_command_matches_install_and_update_only() {
        let args = |list: &[&str]| list.iter().map(|arg| arg.to_string()).collect::<Vec<_>>();
        assert!(is_manual_command(&args(&["desktop", "--install"])));
        assert!(is_manual_command(&args(&["desktop", "--update"])));
        assert!(is_manual_command(&args(&["desktop", "install"])));
        assert!(!is_manual_command(&args(&["desktop"])));
        assert!(!is_manual_command(&args(&["desktop", "--check"])));
        assert!(!is_manual_command(&args(&["--version"])));
    }

    /// Manual install updates an older app, installs a missing one, and leaves
    /// a current one alone; a local file always reinstalls.
    #[test]
    fn manual_step_installs_updates_or_leaves_alone() {
        assert_eq!(manual_step(false, None, false, "v0.1.255"), Step::Install);
        assert_eq!(
            manual_step(true, Some("v0.1.254"), false, "v0.1.255"),
            Step::Update
        );
        assert_eq!(
            manual_step(true, Some("v0.1.255"), false, "v0.1.255"),
            Step::Leave
        );
        assert_eq!(manual_step(true, Some("local"), true, "local"), Step::Update);
    }

    /// The decision that makes a bare `star` install the app.
    #[test]
    fn a_missing_app_is_installed_and_a_current_one_is_left_alone() {
        assert_eq!(step(false, None, "v0.20.2"), Step::Install);
        // A marker with no app behind it is not an install.
        assert_eq!(step(false, Some("v0.20.2"), "v0.20.2"), Step::Install);
        assert_eq!(step(true, Some("v0.20.2"), "v0.20.2"), Step::Leave);
        assert_eq!(step(true, Some("v0.20.2"), "v0.20.3"), Step::Update);
        assert_eq!(step(true, None, "v0.20.2"), Step::Update);
    }

    /// Removing the old entries deletes the bare `Paseo.lnk` file, its folder,
    /// and the folder-shaped Star Desktop link, and leaves the one link the
    /// launcher writes.
    #[test]
    fn removing_stale_entries_leaves_one_star_desktop_link() {
        let base = temp_base("start-menu");
        let programs = base
            .join("Microsoft")
            .join("Windows")
            .join("Start Menu")
            .join("Programs");
        fs::create_dir_all(&programs).expect("create programs");
        let old_link = programs.join("Paseo.lnk");
        let old_folder = programs.join("Paseo");
        let old_folder_link = programs.join("Star Desktop").join("Star Desktop.lnk");
        let kept = start_menu_link_in(&base);
        fs::write(&old_link, b"x").expect("write old link");
        fs::create_dir_all(&old_folder).expect("create old folder");
        fs::write(old_folder.join("Paseo.lnk"), b"x").expect("write old folder link");
        fs::create_dir_all(old_folder_link.parent().expect("parent"))
            .expect("create folder link dir");
        fs::write(&old_folder_link, b"x").expect("write folder link");
        fs::write(&kept, b"x").expect("write kept link");

        remove_stale_start_menu_entries(&base);

        assert!(!old_link.exists(), "the bare old link is deleted");
        assert!(!old_folder.exists(), "the old folder is deleted");
        assert!(!old_folder_link.exists(), "the duplicate is deleted");
        assert!(kept.is_file(), "the one Star Desktop link is kept");
        let _ = fs::remove_dir_all(&base);
    }

    /// A hand-built installer is installed by name, so the app it puts on disk
    /// is Star Desktop even while no release publishes one.
    #[test]
    fn a_local_installer_is_used_by_its_path() {
        let dir = temp_base("local-installer");
        let installer = dir.join("Star-Desktop-Setup-0.20.2-x64.exe");
        fs::write(&installer, b"installer").expect("write installer");

        let found = local_installer_from(Some(installer.as_os_str())).expect("local installer");
        assert_eq!(found, installer);
        let asset = DesktopAsset::local(found);
        assert_eq!(asset.tag, LOCAL_TAG);
        assert_eq!(asset.name, "Star-Desktop-Setup-0.20.2-x64.exe");
        assert_eq!(asset.bytes().expect("read installer"), b"installer");
        assert!(asset.name.starts_with("Star-Desktop"));

        // A path that is not a file falls back to the release feed.
        assert!(local_installer_from(Some(dir.join("missing.exe").as_os_str())).is_none());
        assert!(local_installer_from(None).is_none());
        let _ = fs::remove_dir_all(&dir);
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
