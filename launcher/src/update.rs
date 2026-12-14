//! Self-update: download the latest release from GitHub, extract the new
//! `star-core` binary into a versioned directory, and atomically point the
//! launcher at it.
//!
//! Running cores keep the file they were started from. Installing a new
//! version never overwrites that file, so other Star windows can stay open
//! while new windows start on the new core.
//!
//! Layout:
//!
//! ```text
//! ~/bin/star-core.exe                 legacy fallback
//! ~/bin/current                       active version, e.g. "v0.1.95"
//! ~/bin/versions/v0.1.95/star-core.exe
//! ```
//!
//! Cleanup keeps the current version and one previous version. A version that
//! is still in use may not be removable on Windows, in which case the next
//! cleanup attempt tries again.

use std::fs;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

pub(crate) const GITHUB_RELEASE_LATEST: &str =
    "https://api.github.com/repos/genlabsai/star/releases/latest";
const USER_AGENT: &str = "star-launcher";
const CONNECT_TIMEOUT: Duration = Duration::from_secs(10);
const CALL_TIMEOUT: Duration = Duration::from_secs(120);
/// Transient network failures are common enough that a single failed attempt
/// should not surface to the user as "update failed".
const ATTEMPTS: u32 = 3;
const VERSIONS_DIR: &str = "versions";
const CURRENT_FILE: &str = "current";
const STAGING_PREFIX: &str = ".staging-";
const STAGING_STALE: Duration = Duration::from_secs(60 * 60);
const KEEP_VERSIONS: usize = 2;
/// Setting file recording whether the launcher may replace a working install.
const AUTO_UPDATE_FILE: &str = "auto-update";
/// Environment override for the same setting, for a shell profile or a wrapper.
pub const AUTO_UPDATE_ENV: &str = "STAR_NO_AUTO_UPDATE";
/// Environment override for the release manifest: a path or a `file://` URL to
/// a GitHub release JSON document. It lets the whole download path run against
/// a hand-made manifest, with no release published.
pub const RELEASE_MANIFEST_ENV: &str = "STAR_RELEASE_MANIFEST";
/// The per-release list of sha256 hashes. Every downloaded asset is checked
/// against it before it is used.
const CHECKSUMS_NAME: &str = "checksums.txt";

/// The user's home directory, best effort.
pub(crate) fn home_dir() -> PathBuf {
    std::env::var_os("USERPROFILE")
        .filter(|value| !value.is_empty())
        .or_else(|| std::env::var_os("HOME").filter(|value| !value.is_empty()))
        .map(std::path::PathBuf::from)
        .unwrap_or_else(|| ".".into())
}

/// The directory containing the launcher and its core versions.
pub fn install_dir() -> PathBuf {
    home_dir().join("bin")
}

fn core_binary_name() -> &'static str {
    if cfg!(target_os = "windows") {
        "star-core.exe"
    } else {
        "star-core"
    }
}

fn versions_dir(install_dir: &Path) -> PathBuf {
    install_dir.join(VERSIONS_DIR)
}

fn current_path(install_dir: &Path) -> PathBuf {
    install_dir.join(CURRENT_FILE)
}

/// Resolve the core the next launch should use.
///
/// The versioned path wins when the pointer is valid and the file exists. The
/// legacy root binary remains the fallback for installs created before the
/// versioned layout, or if the pointer is missing or corrupt.
pub fn find_core() -> PathBuf {
    let candidate = find_core_in(&install_dir());
    if candidate.is_file() {
        return candidate;
    }
    // A release bundle ships the core beside the launcher. Without this, the
    // first launch of a bundled install finds nothing at the managed path and
    // downloads a core before it can answer anything -- which is exactly the
    // wait an ACP client's `initialize` cannot survive.
    core_beside_exe(&std::env::current_exe().unwrap_or_default()).unwrap_or(candidate)
}

/// The core that ships next to a launcher, if there is one.
pub fn core_beside_exe(exe: &Path) -> Option<PathBuf> {
    let dir = exe.parent()?;
    let candidate = dir.join(core_binary_name());
    candidate.is_file().then_some(candidate)
}

pub fn find_core_in(install_dir: &Path) -> PathBuf {
    if let Some(version) = read_current(install_dir) {
        let candidate = versions_dir(install_dir)
            .join(&version)
            .join(core_binary_name());
        if candidate.is_file() {
            return candidate;
        }
    }
    install_dir.join(core_binary_name())
}

fn read_current(install_dir: &Path) -> Option<String> {
    let raw = fs::read_to_string(current_path(install_dir)).ok()?;
    let version = raw.trim();
    if safe_version(version) {
        Some(version.to_string())
    } else {
        None
    }
}

pub(crate) fn safe_version(version: &str) -> bool {
    !version.is_empty()
        && version.len() <= 64
        && version != "."
        && version != ".."
        && version
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '.' | '-' | '_'))
}

fn write_current(install_dir: &Path, version: &str) -> Result<(), String> {
    fs::create_dir_all(install_dir)
        .map_err(|e| format!("could not create install directory: {e}"))?;
    let tmp = install_dir.join(".current.tmp");
    let mut file =
        fs::File::create(&tmp).map_err(|e| format!("could not create version pointer: {e}"))?;
    file.write_all(version.as_bytes())
        .map_err(|e| format!("could not write version pointer: {e}"))?;
    file.sync_all()
        .map_err(|e| format!("could not flush version pointer: {e}"))?;
    drop(file);

    // Unix replaces atomically. Windows' MoveFileEx-backed rename also replaces
    // an existing file; the fallback covers filesystems that refuse that.
    if fs::rename(&tmp, current_path(install_dir)).is_err() {
        let _ = fs::remove_file(current_path(install_dir));
        fs::rename(&tmp, current_path(install_dir))
            .map_err(|e| format!("could not activate the new version: {e}"))?;
    }
    Ok(())
}

/// Asset name for the current platform.
fn asset_name() -> &'static str {
    if cfg!(target_os = "windows") && cfg!(target_arch = "x86_64") {
        "star-windows-amd64.zip"
    } else if cfg!(target_os = "linux") && cfg!(target_arch = "x86_64") {
        "star-linux-amd64.tar.gz"
    } else if cfg!(target_os = "linux") && cfg!(target_arch = "aarch64") {
        "star-linux-arm64.tar.gz"
    } else if cfg!(target_os = "macos") && cfg!(target_arch = "x86_64") {
        "star-darwin-amd64.tar.gz"
    } else if cfg!(target_os = "macos") && cfg!(target_arch = "aarch64") {
        "star-darwin-arm64.tar.gz"
    } else {
        "star-linux-amd64.tar.gz" // fallback
    }
}

/// Build an agent with an explicit timeout. Without one, a stalled connection
/// can hang the update indefinitely with the user's terminal already torn down.
fn agent(global: Duration) -> ureq::Agent {
    ureq::Agent::config_builder()
        .user_agent(USER_AGENT)
        .timeout_connect(Some(CONNECT_TIMEOUT))
        .timeout_global(Some(global))
        .build()
        .into()
}

pub(crate) fn request(url: &str) -> Result<ureq::http::Response<ureq::Body>, String> {
    agent(CALL_TIMEOUT)
        .get(url)
        .header("Accept", "application/vnd.github.v3+json")
        .call()
        .map_err(|e| format!("{e}"))
}

/// Retry `op` a few times, sleeping between attempts. The last error is
/// returned if every attempt fails.
pub(crate) fn retry<T, F>(mut op: F) -> Result<T, String>
where
    F: FnMut() -> Result<T, String>,
{
    let mut last = String::from("update failed");
    for attempt in 1..=ATTEMPTS {
        match op() {
            Ok(value) => return Ok(value),
            Err(error) => {
                last = error;
                if attempt < ATTEMPTS {
                    eprintln!("  retrying ({attempt}/{ATTEMPTS})...");
                    std::thread::sleep(Duration::from_millis(500 * attempt as u64));
                }
            }
        }
    }
    Err(last)
}

pub(crate) struct Release {
    version: String,
    asset_name: String,
    asset_url: String,
    checksums_url: Option<String>,
}

/// Find an asset URL in the release JSON without pulling in a full JSON parser.
///
/// GitHub writes `"name"` before `"browser_download_url"` in each asset
/// object. Splitting at the name key keeps the two fields together. The text
/// after the key starts with a colon, so consume that before reading the value.
fn asset_url_from_release(body: &str, wanted: &str) -> Option<String> {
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
        if &rest[..end] != wanted {
            continue;
        }
        // The download URL appears after the name within the same asset object.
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
        return Some(after[..end].to_string());
    }
    None
}

/// The release manifest: the latest GitHub release, or a local file named by
/// `STAR_RELEASE_MANIFEST`.
///
/// A local manifest makes the install path provable without cutting a release:
/// it is the same document GitHub serves from `/releases/latest`.
pub(crate) fn release_json() -> Result<String, String> {
    if let Some(manifest) = std::env::var_os(RELEASE_MANIFEST_ENV).filter(|value| !value.is_empty())
    {
        let manifest = manifest.to_string_lossy().to_string();
        return download_text(&manifest)
            .map_err(|error| format!("could not read the release manifest: {error}"));
    }
    retry(|| {
        let resp = request(GITHUB_RELEASE_LATEST)?;
        resp.into_body()
            .read_to_string()
            .map_err(|e| format!("could not read release metadata: {e}"))
    })
}

/// The local path behind a URL, when there is one. A manifest and its assets
/// may be plain paths or `file://` URLs, so the download path is exercised
/// without a server.
fn local_path(url: &str) -> Option<PathBuf> {
    if let Some(rest) = url.strip_prefix("file://") {
        return Some(PathBuf::from(rest));
    }
    if url.contains("://") {
        return None;
    }
    Some(PathBuf::from(url))
}

fn download_text(url: &str) -> Result<String, String> {
    match local_path(url) {
        Some(path) => fs::read_to_string(&path).map_err(|e| format!("{}: {e}", path.display())),
        None => retry(|| {
            let resp = request(url)?;
            resp.into_body()
                .read_to_string()
                .map_err(|e| format!("could not read {url}: {e}"))
        }),
    }
}

/// The release tag, read from the manifest's `tag_name` field.
pub(crate) fn tag_from_release(body: &str) -> Option<String> {
    value_after_key(body, "tag_name")
}

/// The URL of a named asset in a release manifest.
pub(crate) fn asset_url_of(body: &str, name: &str) -> Option<String> {
    asset_url_from_release(body, name)
}

/// Read one top-level string field from the release JSON.
///
/// The document is parsed without a full JSON parser, the same way the asset
/// list is: find the key, consume its colon and read the quoted value.
fn value_after_key(body: &str, key: &str) -> Option<String> {
    let needle = format!("\"{key}\"");
    let start = body.find(&needle)? + needle.len();
    let rest = body[start..].trim_start().strip_prefix(':')?.trim_start();
    let rest = rest.strip_prefix('"')?;
    let end = rest.find('"')?;
    Some(rest[..end].to_string())
}

/// Fetch the latest release, its platform asset and its checksum list. The
/// version comes from `tag_name`, so a local manifest whose download URLs are
/// local files still reports the right version.
fn fetch_release() -> Result<Release, String> {
    let body = release_json()?;

    let wanted = asset_name();
    let asset_url = asset_url_from_release(&body, wanted)
        .ok_or_else(|| format!("release has no {wanted} asset for this platform"))?;
    let version = tag_from_release(&body)
        .filter(|tag| safe_version(tag))
        .or_else(|| version_from_asset_url(&asset_url))
        .ok_or_else(|| format!("could not determine the release version from {asset_url}"))?;
    if !safe_version(&version) {
        return Err(format!(
            "release version is not safe to use as a directory: {version}"
        ));
    }
    Ok(Release {
        version,
        asset_name: wanted.to_string(),
        asset_url,
        checksums_url: asset_url_from_release(&body, CHECKSUMS_NAME),
    })
}

/// The sha256 a `checksums.txt` records for one asset name.
///
/// `sha256sum` writes `<hash>  <name>`; a binary-mode line writes
/// `<hash> *<name>`. A line with a path keeps only the file name, so the same
/// list works whichever folder it was made in.
pub(crate) fn expected_sha256(checksums: &str, name: &str) -> Option<String> {
    for line in checksums.lines() {
        let line = line.trim();
        if line.is_empty() {
            continue;
        }
        let mut parts = line.splitn(2, char::is_whitespace);
        let hash = parts.next()?;
        let file = parts.next()?.trim().trim_start_matches('*');
        let file = file.rsplit(['/', '\\']).next().unwrap_or(file);
        if file == name && hash.len() == 64 && hash.chars().all(|c| c.is_ascii_hexdigit()) {
            return Some(hash.to_ascii_lowercase());
        }
    }
    None
}

/// The lowercase sha256 of `bytes`.
pub(crate) fn sha256_hex(bytes: &[u8]) -> String {
    use sha2::{Digest, Sha256};
    let digest = Sha256::digest(bytes);
    let mut out = String::with_capacity(64);
    for byte in digest {
        out.push_str(&format!("{byte:02x}"));
    }
    out
}

/// Check a downloaded asset against the release's `checksums.txt`.
///
/// A missing entry is an error: an unchecked download is never used. The same
/// check protects the core and the desktop installer.
pub(crate) fn verify_bytes(name: &str, bytes: &[u8], checksums: &str) -> Result<(), String> {
    let expected = expected_sha256(checksums, name)
        .ok_or_else(|| format!("checksums.txt has no entry for {name}"))?;
    let actual = sha256_hex(bytes);
    if actual != expected {
        return Err(format!(
            "checksum mismatch for {name}: expected {expected}, got {actual}"
        ));
    }
    Ok(())
}

/// The release's checksum list. No list, no install.
pub(crate) fn checksums_text(url: Option<&str>) -> Result<String, String> {
    let url = url.ok_or_else(|| {
        format!("the release has no {CHECKSUMS_NAME} to verify the download against")
    })?;
    download_text(url)
}

/// Download the core archive and verify it before it can be installed.
fn fetch_verified_archive(release: &Release) -> Result<Vec<u8>, String> {
    let checksums = checksums_text(release.checksums_url.as_deref())?;
    let archive = download(&release.asset_url)?;
    verify_bytes(&release.asset_name, &archive, &checksums)?;
    Ok(archive)
}

fn version_from_asset_url(url: &str) -> Option<String> {
    let rest = url.split_once("/download/")?.1;
    let version = rest.split('/').next()?;
    if safe_version(version) {
        Some(version.to_string())
    } else {
        None
    }
}

/// Download bytes from a URL, or read them from a local path.
pub(crate) fn download(url: &str) -> Result<Vec<u8>, String> {
    if let Some(path) = local_path(url) {
        return fs::read(&path).map_err(|e| format!("could not read {}: {e}", path.display()));
    }
    retry(|| {
        let resp = agent(CALL_TIMEOUT)
            .get(url)
            .call()
            .map_err(|e| format!("{e}"))?;
        let mut buf = Vec::new();
        resp.into_body()
            .into_reader()
            .read_to_end(&mut buf)
            .map_err(|e| format!("could not read download: {e}"))?;
        if buf.is_empty() {
            return Err("download returned no data".into());
        }
        Ok(buf)
    })
}

/// Extract the core binary from a .zip archive (Windows).
#[cfg(target_os = "windows")]
fn extract_core(archive_bytes: &[u8], dest: &Path) -> Result<(), String> {
    use std::io::Cursor;
    let reader = Cursor::new(archive_bytes);
    let mut archive = zip::ZipArchive::new(reader)
        .map_err(|e| format!("could not open the downloaded archive: {e}"))?;

    let core_name = core_binary_name();
    for i in 0..archive.len() {
        let mut file = archive
            .by_index(i)
            .map_err(|e| format!("could not read archive entry: {e}"))?;
        let name = file.name().replace('\\', "/");
        if name.ends_with(core_name) {
            let mut buf = Vec::new();
            file.read_to_end(&mut buf)
                .map_err(|e| format!("could not read {core_name} from the archive: {e}"))?;
            write_core(dest, &buf)?;
            return Ok(());
        }
    }
    Err(format!("{core_name} was not in the downloaded archive"))
}

/// Extract the core binary from a .tar.gz archive (Unix).
#[cfg(not(target_os = "windows"))]
fn extract_core(archive_bytes: &[u8], dest: &Path) -> Result<(), String> {
    use std::io::Cursor;
    let gz = flate2::read::GzDecoder::new(Cursor::new(archive_bytes));
    let mut archive = tar::Archive::new(gz);
    let core_name = core_binary_name();

    for entry in archive
        .entries()
        .map_err(|e| format!("could not read the downloaded archive: {e}"))?
    {
        let mut entry = entry.map_err(|e| format!("could not read archive entry: {e}"))?;
        let path = entry
            .path()
            .map_err(|e| format!("bad path in archive: {e}"))?
            .to_path_buf();
        if path.file_name().map(|n| n == core_name).unwrap_or(false) {
            let mut buf = Vec::new();
            entry
                .read_to_end(&mut buf)
                .map_err(|e| format!("could not read {core_name} from the archive: {e}"))?;
            write_core(dest, &buf)?;
            return Ok(());
        }
    }
    Err(format!("{core_name} was not in the downloaded archive"))
}

fn write_core(dest: &Path, data: &[u8]) -> Result<(), String> {
    let mut file =
        fs::File::create(dest).map_err(|e| format!("could not create the new core: {e}"))?;
    file.write_all(data)
        .map_err(|e| format!("could not write the new binary: {e}"))?;
    file.sync_all()
        .map_err(|e| format!("could not flush the new binary: {e}"))?;
    drop(file);

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(dest, fs::Permissions::from_mode(0o755))
            .map_err(|e| format!("could not make star-core executable: {e}"))?;
    }
    Ok(())
}

/// What the launcher did about the core on this start.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum CoreUpdate {
    /// The user turned auto-update off; nothing was checked.
    Off,
    /// The installed core is the latest release.
    Current,
    /// A newer release is installed and is what this launch runs.
    Updated { from: Option<String>, to: String },
    /// The update did not finish; the installed core is untouched.
    Failed(String),
}

/// Is auto-update turned off?
///
/// The environment wins, so a shell profile or a wrapper can pin it. The file
/// is the durable half: it lives beside the versioned cores, so it survives a
/// restart on a machine whose launcher is started from a menu and has no shell
/// environment to inherit.
pub fn auto_update_disabled(install_dir: &Path) -> bool {
    if let Some(value) = std::env::var_os(AUTO_UPDATE_ENV) {
        let value = value.to_string_lossy().to_ascii_lowercase();
        if matches!(value.as_str(), "1" | "true" | "on" | "yes") {
            return true;
        }
    }
    let Ok(raw) = fs::read_to_string(install_dir.join(AUTO_UPDATE_FILE)) else {
        return false;
    };
    let value = raw.trim().to_ascii_lowercase();
    matches!(value.as_str(), "off" | "false" | "0" | "no")
}

/// Record the auto-update setting next to the versions it controls.
pub fn set_auto_update(install_dir: &Path, enabled: bool) -> Result<(), String> {
    fs::create_dir_all(install_dir)
        .map_err(|e| format!("could not create install directory: {e}"))?;
    let value = if enabled { "on\n" } else { "off\n" };
    fs::write(install_dir.join(AUTO_UPDATE_FILE), value)
        .map_err(|e| format!("could not save the auto-update setting: {e}"))
}

/// The numeric part of a release tag: `v0.1.203` -> `(0, 1, 203)`.
fn version_key(version: &str) -> Option<(u64, u64, u64)> {
    let rest = version.strip_prefix('v').unwrap_or(version);
    let mut parts = rest.split('.');
    let major = parts.next()?.parse().ok()?;
    let minor = parts.next()?.parse().ok()?;
    let patch = parts.next()?.parse().ok()?;
    if parts.next().is_some() {
        return None;
    }
    Some((major, minor, patch))
}

/// Is `latest` a release this install should move to?
///
/// A tag that cannot be compared is never newer: a hand-built or pre-release
/// core must not be replaced by whatever the release feed happens to hold,
/// and a feed that went backwards must not downgrade a working install.
pub fn is_newer(latest: &str, current: &str) -> bool {
    match (version_key(latest), version_key(current)) {
        (Some(latest), Some(current)) => latest > current,
        _ => false,
    }
}

/// Check the release feed and install a newer core, before the core starts.
///
/// This is the same versioned install the on-demand path uses, so no session
/// is interrupted: a new binary is written beside the running ones and the
/// `current` pointer moves, and every window that is open keeps the file it
/// started from. A current install costs one network call.
pub fn auto_update_core(install_dir: &Path) -> CoreUpdate {
    if auto_update_disabled(install_dir) {
        return CoreUpdate::Off;
    }
    let release = match fetch_release() {
        Ok(release) => release,
        Err(error) => return CoreUpdate::Failed(error),
    };

    let current = read_current(install_dir);
    let needed = match current.as_deref() {
        // An install from before the versioned layout has no pointer. Bring
        // it onto it once; that is also the first-install path.
        None => true,
        Some(current) => is_newer(&release.version, current),
    };
    if !needed {
        return CoreUpdate::Current;
    }

    let dest = versions_dir(install_dir)
        .join(&release.version)
        .join(core_binary_name());
    if dest.is_file() {
        // A previous attempt downloaded this version but stopped before it
        // published the pointer, or a running window installed it.
        if let Err(error) = write_current(install_dir, &release.version) {
            return CoreUpdate::Failed(error);
        }
        cleanup_install(install_dir);
        return CoreUpdate::Updated {
            from: current,
            to: release.version,
        };
    }

    let installed = fetch_verified_archive(&release)
        .and_then(|archive| install_archive(install_dir, &release.version, &archive, false));
    match installed {
        Ok(_) => CoreUpdate::Updated {
            from: current,
            to: release.version,
        },
        Err(error) => CoreUpdate::Failed(error),
    }
}

/// Install the latest core version and atomically make it the launch target.
///
/// The archive is extracted into a staging directory first, then the complete
/// directory is renamed into `versions/<tag>`. A crash leaves either the old
/// pointer or a staging directory, never a half-written active core.
pub fn perform_update(install_dir: &Path) -> Result<PathBuf, String> {
    eprintln!("Checking for updates...");
    let release = fetch_release()?;
    let dest_dir = versions_dir(install_dir).join(&release.version);
    let dest = dest_dir.join(core_binary_name());

    if dest.is_file() {
        // The version is already downloaded. A previous attempt may have
        // stopped after extraction but before publishing the pointer.
        write_current(install_dir, &release.version)?;
        cleanup_install(install_dir);
        eprintln!("Update installed.");
        return Ok(dest);
    }

    eprintln!("Downloading update...");
    let archive = fetch_verified_archive(&release)?;
    install_archive(install_dir, &release.version, &archive, true)
}

/// Install an already-downloaded archive into a versioned directory.
///
/// Keeping this separate from the network call makes the promotion path
/// testable with a local archive and, importantly, keeps the current version
/// untouched until the complete new directory is ready.
///
/// `progress` prints the steps for the on-demand path, where the terminal is
/// already the user's. The startup path passes `false` and reports one line
/// when it is done, because it is about to take the screen for the splash.
fn install_archive(
    install_dir: &Path,
    version: &str,
    archive: &[u8],
    progress: bool,
) -> Result<PathBuf, String> {
    if !safe_version(version) {
        return Err(format!(
            "release version is not safe to use as a directory: {version}"
        ));
    }
    if progress {
        eprintln!("Installing update...");
    }

    let versions = versions_dir(install_dir);
    let dest_dir = versions.join(version);
    let dest = dest_dir.join(core_binary_name());

    fs::create_dir_all(&versions)
        .map_err(|e| format!("could not create versions directory: {e}"))?;
    let staging = versions.join(format!("{STAGING_PREFIX}{version}-{}", std::process::id()));
    let _ = fs::remove_dir_all(&staging);
    fs::create_dir_all(&staging).map_err(|e| format!("could not create staging directory: {e}"))?;

    let staging_core = staging.join(core_binary_name());
    if let Err(error) = extract_core(archive, &staging_core) {
        let _ = fs::remove_dir_all(&staging);
        return Err(error);
    }

    if dest_dir.exists() {
        // A partial directory from an interrupted attempt has no usable core.
        let _ = fs::remove_dir_all(&dest_dir);
    }

    let mut renamed = false;
    let mut last_error = String::new();
    for attempt in 0..10u64 {
        match fs::rename(&staging, &dest_dir) {
            Ok(()) => {
                renamed = true;
                break;
            }
            Err(e) => {
                last_error = e.to_string();
                std::thread::sleep(Duration::from_millis(100 * (attempt + 1)));
            }
        }
    }
    if !renamed {
        let _ = fs::remove_dir_all(&staging);
        return Err(format!(
            "could not activate version {version}: {last_error}"
        ));
    }

    write_current(install_dir, version)?;
    cleanup_install(install_dir);
    if progress {
        eprintln!("Update installed.");
    }
    Ok(dest)
}

/// Remove old versions and stale staging/backup files.
///
/// Deletion is deliberately best-effort: on Windows a core that is still
/// running cannot be deleted, and that is correct. It will be picked up by
/// cleanup on a later launch. Only the current version and one previous version
/// are retained, so inactive downloads cannot accumulate.
pub fn cleanup_install(install_dir: &Path) {
    let versions = versions_dir(install_dir);
    let current = read_current(install_dir);

    let mut candidates: Vec<(String, PathBuf, SystemTime)> = Vec::new();
    if let Ok(entries) = fs::read_dir(&versions) {
        for entry in entries.flatten() {
            let Ok(file_type) = entry.file_type() else {
                continue;
            };
            if !file_type.is_dir() {
                continue;
            }
            let name = entry.file_name().to_string_lossy().to_string();
            let modified = entry
                .metadata()
                .and_then(|m| m.modified())
                .unwrap_or(SystemTime::UNIX_EPOCH);

            if name.starts_with(STAGING_PREFIX) {
                if modified.elapsed().unwrap_or_default() > STAGING_STALE {
                    let _ = fs::remove_dir_all(entry.path());
                }
                continue;
            }

            if safe_version(&name) {
                candidates.push((name, entry.path(), modified));
            }
        }
    }

    // Newest first. Keep the active version even if its mtime is older, then
    // one previous version for rollback.
    candidates.sort_by_key(|a| std::cmp::Reverse(a.2));
    let mut keep: Vec<String> = Vec::new();
    if let Some(version) = current {
        keep.push(version);
    }
    for (name, _, _) in &candidates {
        if keep.len() >= KEEP_VERSIONS {
            break;
        }
        if !keep.contains(name) {
            keep.push(name.clone());
        }
    }

    for (name, path, _) in candidates {
        if keep.contains(&name) {
            continue;
        }
        let _ = fs::remove_dir_all(path);
    }

    // Files left by the old in-place updater.
    let _ = fs::remove_file(install_dir.join(".star-core-update.tmp"));
    let _ = fs::remove_file(install_dir.join(".star-core-old.bak"));
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    fn temp_dir(tag: &str) -> PathBuf {
        let path = std::env::temp_dir().join(format!(
            "star-version-test-{tag}-{}-{:?}",
            std::process::id(),
            std::thread::current().id()
        ));
        let _ = fs::remove_dir_all(&path);
        fs::create_dir_all(&path).expect("create temp dir");
        path
    }

    fn add_version(install: &Path, version: &str) {
        let dir = versions_dir(install).join(version);
        fs::create_dir_all(&dir).expect("create version dir");
        fs::write(dir.join(core_binary_name()), version.as_bytes()).expect("write core");
        std::thread::sleep(Duration::from_millis(20));
    }

    #[test]
    fn a_bundled_core_beside_the_launcher_is_found() {
        let dir = temp_dir("beside");
        let launcher = dir.join(if cfg!(windows) { "star.exe" } else { "star" });
        fs::write(&launcher, b"launcher").expect("write launcher");
        assert_eq!(core_beside_exe(&launcher), None);

        let core = dir.join(core_binary_name());
        fs::write(&core, b"core").expect("write core");
        assert_eq!(core_beside_exe(&launcher), Some(core));
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn current_pointer_selects_versioned_core() {
        let install = temp_dir("current");
        add_version(&install, "v0.1.94");
        add_version(&install, "v0.1.95");
        write_current(&install, "v0.1.95").expect("write current");

        assert_eq!(
            find_core_in(&install),
            versions_dir(&install)
                .join("v0.1.95")
                .join(core_binary_name())
        );
        let _ = fs::remove_dir_all(install);
    }

    #[test]
    fn missing_or_unsafe_pointer_falls_back_to_legacy_core() {
        let install = temp_dir("fallback");
        fs::write(install.join(core_binary_name()), b"legacy").expect("write legacy");

        assert_eq!(find_core_in(&install), install.join(core_binary_name()));
        fs::write(current_path(&install), b"../../escape").expect("write unsafe pointer");
        assert_eq!(find_core_in(&install), install.join(core_binary_name()));
        let _ = fs::remove_dir_all(install);
    }

    #[test]
    fn cleanup_keeps_current_and_one_previous_version() {
        let install = temp_dir("cleanup");
        add_version(&install, "v0.1.91");
        add_version(&install, "v0.1.92");
        add_version(&install, "v0.1.93");
        write_current(&install, "v0.1.92").expect("write current");

        cleanup_install(&install);

        assert!(versions_dir(&install).join("v0.1.92").is_dir());
        assert!(versions_dir(&install).join("v0.1.93").is_dir());
        assert!(!versions_dir(&install).join("v0.1.91").is_dir());
        let _ = fs::remove_dir_all(install);
    }

    #[test]
    fn cleanup_never_deletes_the_current_version() {
        let install = temp_dir("keep-current");
        add_version(&install, "v0.1.90");
        add_version(&install, "v0.1.91");
        add_version(&install, "v0.1.92");
        write_current(&install, "v0.1.90").expect("write current");

        cleanup_install(&install);

        assert!(versions_dir(&install).join("v0.1.90").is_dir());
        assert!(versions_dir(&install).join("v0.1.92").is_dir());
        assert!(!versions_dir(&install).join("v0.1.91").is_dir());
        let _ = fs::remove_dir_all(install);
    }

    #[cfg(not(target_os = "windows"))]
    fn test_archive(contents: &[u8]) -> Vec<u8> {
        use flate2::Compression;
        use flate2::write::GzEncoder;
        use tar::{Builder, Header};

        let gz = GzEncoder::new(Vec::new(), Compression::default());
        let mut builder = Builder::new(gz);
        let mut header = Header::new_gnu();
        header
            .set_path("star-linux-amd64/star-core")
            .expect("archive path");
        header.set_size(contents.len() as u64);
        header.set_mode(0o755);
        header.set_cksum();
        builder
            .append(&header, contents)
            .expect("append archive core");
        builder
            .into_inner()
            .expect("finish archive")
            .finish()
            .expect("finish gzip")
    }

    #[cfg(not(target_os = "windows"))]
    #[test]
    fn archive_install_publishes_pointer_and_bounds_versions() {
        let install = temp_dir("archive");

        install_archive(&install, "v0.1.99", &test_archive(b"one"), false)
            .expect("install first archive");
        assert_eq!(read_current(&install).as_deref(), Some("v0.1.99"));
        assert!(versions_dir(&install).join("v0.1.99/star-core").is_file());

        std::thread::sleep(Duration::from_millis(20));
        install_archive(&install, "v0.1.100", &test_archive(b"two"), false)
            .expect("install second archive");
        assert_eq!(read_current(&install).as_deref(), Some("v0.1.100"));
        assert!(versions_dir(&install).join("v0.1.99/star-core").is_file());

        std::thread::sleep(Duration::from_millis(20));
        install_archive(&install, "v0.1.101", &test_archive(b"three"), false)
            .expect("install third archive");
        assert_eq!(read_current(&install).as_deref(), Some("v0.1.101"));
        assert!(versions_dir(&install).join("v0.1.100/star-core").is_file());
        assert!(versions_dir(&install).join("v0.1.101/star-core").is_file());
        assert!(!versions_dir(&install).join("v0.1.99").exists());
        let _ = fs::remove_dir_all(install);
    }

    #[test]
    fn finds_the_platform_asset_after_its_name() {
        let body = r#"{
            "tag_name": "v0.1.100",
            "name": "v0.1.100",
            "assets": [
                {
                    "name": "checksums.txt",
                    "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.1.100/checksums.txt"
                },
                {
                    "name": "star-linux-amd64.tar.gz",
                    "browser_download_url": "https://github.com/GenLabsAI/star/releases/download/v0.1.100/star-linux-amd64.tar.gz"
                }
            ]
        }"#;

        assert_eq!(
            asset_url_from_release(body, "star-linux-amd64.tar.gz").as_deref(),
            Some(
                "https://github.com/GenLabsAI/star/releases/download/v0.1.100/star-linux-amd64.tar.gz"
            )
        );
        assert_eq!(asset_url_from_release(body, "star-windows-amd64.zip"), None);
    }

    #[test]
    fn a_newer_release_is_newer_and_an_older_one_is_not() {
        assert!(is_newer("v0.1.203", "v0.1.202"));
        assert!(is_newer("v0.2.0", "v0.1.203"));
        assert!(is_newer("v1.0.0", "v0.99.99"));
        assert!(!is_newer("v0.1.203", "v0.1.203"));
        // A feed that went backwards must not replace a working install.
        assert!(!is_newer("v0.1.202", "v0.1.203"));
        // Uncomparable tags never force a change.
        assert!(!is_newer("nightly", "v0.1.203"));
        assert!(!is_newer("v0.1.203-rc1", "v0.1.202"));
        assert!(!is_newer("v0.1.203", "dev"));
    }

    #[test]
    fn the_setting_survives_and_turns_updates_off() {
        let install = temp_dir("setting");
        assert!(!auto_update_disabled(&install), "default is on");

        set_auto_update(&install, false).expect("turn auto-update off");
        assert!(auto_update_disabled(&install));
        // A fresh launcher reads the same file, so the choice survives a
        // restart.
        assert!(auto_update_disabled(&install));

        set_auto_update(&install, true).expect("turn auto-update back on");
        assert!(!auto_update_disabled(&install));
        let _ = fs::remove_dir_all(install);
    }

    #[test]
    fn an_off_setting_skips_the_check_without_network() {
        // No network is available in the test sandbox; an Off answer proves
        // the check never ran.
        let install = temp_dir("off");
        set_auto_update(&install, false).expect("turn auto-update off");
        assert_eq!(auto_update_core(&install), CoreUpdate::Off);
        let _ = fs::remove_dir_all(install);
    }

    #[test]
    fn a_local_manifest_names_its_version_and_assets() {
        // A hand-made manifest points at local files, so it cannot carry a
        // version in the URL. `tag_name` is the version either way.
        let body = r#"{
            "tag_name": "v0.1.999",
            "assets": [
                {"name": "checksums.txt", "browser_download_url": "file:///tmp/x/checksums.txt"},
                {"name": "star-linux-amd64.tar.gz", "browser_download_url": "file:///tmp/x/star-linux-amd64.tar.gz"}
            ]
        }"#;
        assert_eq!(tag_from_release(body).as_deref(), Some("v0.1.999"));
        assert_eq!(
            asset_url_of(body, "star-linux-amd64.tar.gz").as_deref(),
            Some("file:///tmp/x/star-linux-amd64.tar.gz")
        );
        assert_eq!(asset_url_of(body, "Star-Desktop-Setup-0.1.999-x64.exe"), None);
    }

    #[test]
    fn checksums_are_parsed_and_enforced() {
        let checksums = "\n  0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  star-linux-amd64.tar.gz\n\n";
        assert_eq!(
            expected_sha256(checksums, "star-linux-amd64.tar.gz").as_deref(),
            Some("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
        );

        // A binary-mode line and a path-prefixed line name the same file.
        let binary = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef *dist/Star-Desktop-0.1.9-x64.exe";
        assert_eq!(
            expected_sha256(binary, "Star-Desktop-0.1.9-x64.exe").as_deref(),
            Some("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
        );

        // Right bytes pass, wrong bytes fail, and an unlisted asset never
        // passes: a download is not used without its hash.
        let bytes = b"the core";
        let hash = sha256_hex(bytes);
        let good = format!("{hash}  star-linux-amd64.tar.gz\n");
        assert!(verify_bytes("star-linux-amd64.tar.gz", bytes, &good).is_ok());
        let bad = format!("{}  star-linux-amd64.tar.gz\n", sha256_hex(b"other"));
        let error = verify_bytes("star-linux-amd64.tar.gz", bytes, &bad).unwrap_err();
        assert!(error.contains("checksum mismatch"), "{error}");
        let error = verify_bytes("star-windows-amd64.zip", bytes, &good).unwrap_err();
        assert!(error.contains("no entry"), "{error}");
    }

    #[test]
    fn a_local_path_downloads_like_a_url() {
        let dir = temp_dir("local-download");
        let file = dir.join("star-linux-amd64.tar.gz");
        fs::write(&file, b"archive bytes").expect("write asset");

        assert_eq!(download(&file.to_string_lossy()).expect("read path"), b"archive bytes");
        let url = format!("file://{}", file.to_string_lossy());
        assert_eq!(download(&url).expect("read file url"), b"archive bytes");
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn version_comes_from_the_asset_url() {
        assert_eq!(
            version_from_asset_url(
                "https://github.com/genlabsai/star/releases/download/v0.1.95/star-windows-amd64.zip"
            )
            .as_deref(),
            Some("v0.1.95")
        );
        assert_eq!(
            version_from_asset_url("https://example.com/not-a-release"),
            None
        );
        assert_eq!(
            version_from_asset_url("https://x/download/../evil/file"),
            None
        );
    }
}
