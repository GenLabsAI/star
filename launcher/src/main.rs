//! The `star` launcher: renders the splash banner, supervises the Go core, and
//! coordinates versioned self-updates across every running instance.

use std::io::{self, Write};
use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use star_launcher::coord::{self, Coord};
use star_launcher::desktop;
use star_launcher::handshake;
use star_launcher::splash;
use star_launcher::{platform, term, update};

/// Core exits closer together than this are treated as a bootloop rather than
/// as a user-initiated update.
const RAPID_EXIT_WINDOW: Duration = Duration::from_secs(10);
const MAX_RAPID_UPDATES: u32 = 3;

/// Invocations that print and exit instead of running the TUI.
///
/// The splash owns the alternate screen and takes it before the core is even
/// started, so a command whose entire output is a few lines prints them onto a
/// screen the launcher hands back when the process exits: `star --version` put
/// the version on screen for a moment and then took it away, and a mistyped
/// command lost its error the same way.
///
/// The root command is the only one that runs the TUI, and it takes no
/// positional arguments: every other invocation names a command (`star dirs`) or
/// asks for output with a flag (`star --version`). A bare word therefore means
/// "print and exit". Words that are the value of a flag are skipped, so
/// `star -s <session>` keeps its splash; mistaking a value for a command only
/// skips a splash, which is harmless, while the other way round loses output.
const ONE_SHOT_FLAGS: &[&str] = &["--version", "-v", "--help", "-h"];

/// Flags that take a value, so the word after them is not a command name.
const VALUE_FLAGS: &[&str] = &[
    "-c",
    "--cwd",
    "-D",
    "--data-dir",
    "-H",
    "--host",
    "-s",
    "--session",
    "--channels",
];

/// Reports whether args run the ACP server, which Star Desktop spawns as its
/// provider. It is long-lived like the TUI, but it must answer `initialize`
/// without waiting for a download.
fn is_acp_invocation(args: &[String]) -> bool {
    let mut value_follows = false;
    for arg in args {
        if value_follows {
            value_follows = false;
            continue;
        }
        if VALUE_FLAGS.contains(&arg.as_str()) {
            value_follows = true;
            continue;
        }
        if arg.starts_with('-') {
            continue;
        }
        return arg == "acp";
    }
    false
}

/// Reports whether args ask the core for output instead of the TUI.
fn is_one_shot(args: &[String]) -> bool {
    let mut value_follows = false;
    for arg in args {
        if value_follows {
            value_follows = false;
            continue;
        }
        if ONE_SHOT_FLAGS.contains(&arg.as_str()) {
            return true;
        }
        if VALUE_FLAGS.contains(&arg.as_str()) {
            value_follows = true;
            continue;
        }
        if !arg.starts_with('-') {
            // A command name: the core runs it and exits instead of the TUI.
            return true;
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::{is_acp_invocation, is_one_shot};

    fn args(list: &[&str]) -> Vec<String> {
        list.iter().map(|arg| arg.to_string()).collect()
    }

    #[test]
    fn the_tui_invocation_keeps_its_splash() {
        assert!(!is_one_shot(&args(&[])));
        assert!(!is_one_shot(&args(&["--continue"])));
        assert!(!is_one_shot(&args(&["-y"])));
        assert!(!is_one_shot(&args(&["-s", "abc123"])));
        assert!(!is_one_shot(&args(&["--session=abc123"])));
        assert!(!is_one_shot(&args(&["-c", "/tmp/project", "--yolo"])));
    }

    #[test]
    fn commands_and_their_typographical_relatives_do_not() {
        assert!(is_one_shot(&args(&["--version"])));
        assert!(is_one_shot(&args(&["-h"])));
        assert!(is_one_shot(&args(&["dirs"])));
        assert!(is_one_shot(&args(&["--cwd", "/tmp", "models"])));
        // A mistyped command must print its error where the user can read it.
        assert!(is_one_shot(&args(&["bogus"])));
    }

    #[test]
    fn only_the_acp_command_updates_the_core_in_the_background() {
        assert!(is_acp_invocation(&args(&["acp"])));
        assert!(is_acp_invocation(&args(&["-c", "/tmp", "acp"])));
        // A value that happens to be `acp` is not the command, and other
        // one-shot commands stay without a network pass.
        assert!(!is_acp_invocation(&args(&["-s", "acp"])));
        assert!(!is_acp_invocation(&args(&["--version"])));
        assert!(!is_acp_invocation(&args(&["dirs"])));
        assert!(!is_acp_invocation(&args(&[])));
    }
}

/// Leave the alternate screen without touching the main screen's contents.
///
/// A successful handoff deliberately leaves the alternate screen active. The
/// Go core takes over that same screen, so there is no ?1049 exit/re-entry for
/// a terminal to restore a stale buffer through. The launcher still owns the
/// final restore when the core goes away, even if the core was killed before
/// Bubble Tea could clean up.
fn leave_alt_screen(stdout: &Arc<Mutex<io::Stdout>>) {
    if let Ok(mut out) = stdout.lock() {
        let _ = out.write_all(b"\x1b[?1049l\x1b[?25h\x1b[0m\x1b[r");
        let _ = out.flush();
    }
}

/// Restore the terminal after a failed launch.
fn restore_terminal(stdout: &Arc<Mutex<io::Stdout>>) {
    if let Ok(mut out) = stdout.lock() {
        let _ = out.write_all(b"\x1b[2J\x1b[H\x1b[?1049l\x1b[?25h\x1b[0m\x1b[r");
        let _ = out.flush();
    }
}

/// Print the desktop results once the terminal is the user's again.
///
/// The desktop install runs on a background thread, so its one-line result
/// cannot be written when it happens: the core owns the screen by then. It is
/// shown here instead, when the screen is back, so a failure is never silent.
fn flush_desktop_messages() {
    let messages = desktop::take_messages();
    if messages.is_empty() {
        // A short launch can end while the background install is still
        // writing. Say so: the next start tries again, and the details are in
        // the log.
        if desktop::install_interrupted() {
            eprintln!(
                "  Star Desktop update did not finish; it will try again on the next start (see {}).",
                desktop::log_file().display()
            );
        }
        return;
    }
    for message in messages {
        eprintln!("  {message}");
    }
}

/// `star --auto-update on|off|status`, handled before anything takes the
/// screen.
///
/// The launcher owns this setting because the launcher is the piece that
/// updates, and the value is a file beside the downloaded versions, so it
/// survives a restart. Returns the exit code when the arguments ask for it.
fn auto_update_command(args: &[String]) -> Option<i32> {
    let mut value = None;
    let mut handled = false;
    for (index, arg) in args.iter().enumerate() {
        if arg == "--auto-update" {
            handled = true;
            value = args.get(index + 1).map(String::as_str);
            break;
        }
        if let Some(rest) = arg.strip_prefix("--auto-update=") {
            handled = true;
            value = Some(rest);
            break;
        }
    }
    if !handled {
        return None;
    }

    let install_dir = update::install_dir();
    let result = match value.unwrap_or("status") {
        "on" | "true" => update::set_auto_update(&install_dir, true)
            .map(|()| String::from("Star auto-update is on.")),
        "off" | "false" => update::set_auto_update(&install_dir, false)
            .map(|()| String::from("Star auto-update is off.")),
        "status" => Ok(if update::auto_update_disabled(&install_dir) {
            "Star auto-update is off."
        } else {
            "Star auto-update is on."
        }
        .to_string()),
        other => Err(format!(
            "unknown --auto-update value {other:?}; use on, off or status"
        )),
    };
    Some(match result {
        Ok(message) => {
            println!("  {message}");
            0
        }
        Err(error) => {
            eprintln!("  {error}");
            2
        }
    })
}

/// Install a newer core before this launch, and say so in one line.
///
/// This runs before the core starts, so no running session is touched: the
/// install writes a new versioned binary and then moves the `current` pointer,
/// and every other window keeps the file it started from. The next start uses
/// the new version. Nothing happens when another instance already holds the
/// install lock, or when the user turned auto-update off.
fn core_update_message(outcome: update::CoreUpdate) -> Option<String> {
    match outcome {
        update::CoreUpdate::Updated {
            from: Some(from),
            to,
        } => Some(format!("Star core updated to {to} (was {from}).")),
        update::CoreUpdate::Updated { from: None, to } => {
            Some(format!("Star core updated to {to}."))
        }
        update::CoreUpdate::Failed(reason) => Some(format!(
            "Star core update failed: {reason}. Continuing on the installed version."
        )),
        update::CoreUpdate::Current | update::CoreUpdate::Off => None,
    }
}

fn auto_update_core(coord: &Coord, pid: u32) {
    if !coord.acquire_install_lock(pid) {
        return;
    }
    let outcome = update::auto_update_core(&update::install_dir());
    coord.release_install_lock();

    if let Some(message) = core_update_message(outcome) {
        eprintln!("  {message}");
    }
}

/// Update the core without holding up start. Used for the long-lived ACP
/// server, whose client cannot wait for a download before `initialize`. The
/// current window keeps running its core; the next launch uses the new one.
fn auto_update_core_in_background(root: std::path::PathBuf, pid: u32) {
    thread::spawn(move || {
        let coord = Coord::at(root);
        if !coord.acquire_install_lock(pid) {
            return;
        }
        let install_dir = update::install_dir();
        let outcome = update::auto_update_core(&install_dir);
        coord.release_install_lock();
        if let Some(message) = core_update_message(outcome) {
            desktop::report_core_result(&install_dir, message);
        }
    });
}

fn run_core(coord: &Coord) -> i32 {
    let pid = std::process::id();
    let stdout = Arc::new(Mutex::new(io::stdout()));
    let tty = platform::is_tty();
    let stop = Arc::new(AtomicBool::new(false));
    let mut animation = None;
    let start = Instant::now();
    // Stamped into the core's environment so it can tell a request that
    // arrived after this launch from a leftover one from an earlier run.
    let launched_nanos = coord::now_nanos();

    let mut args: Vec<String> = std::env::args().skip(1).collect();
    // A command that prints and exits has no screen to keep: a splash would
    // take the alternate screen and swallow the output when it is handed back.
    // Only an interactive launch takes the screen.
    let splash = tty && !is_one_shot(&args);

    if splash {
        if let Ok(mut out) = stdout.lock() {
            // Reset any scroll region inherited from whatever ran before us
            // (vim, a pager, a fancy prompt). With a region active, frames
            // written below its last row scroll the screen, and the diff then
            // paints against a moved grid, leaving ghost copies of the banner.
            let _ = out.write_all(term::ENTER);
            let _ = out.flush();
        }

        let stop_clone = Arc::clone(&stop);
        let stdout_clone = Arc::clone(&stdout);
        animation = Some(thread::spawn(move || {
            let mut size = platform::console_size();
            let mut banner = splash::Splash::new(size.0, size.1);
            while !stop_clone.load(Ordering::Relaxed) {
                // A terminal restored from a saved session can resize during
                // startup. Rebuild on the new grid rather than painting the
                // old layout into a different-sized screen.
                let current = platform::console_size();
                if current != size {
                    size = current;
                    banner = splash::Splash::new(size.0, size.1);
                }
                let bytes = banner.frame(start.elapsed());
                if let Ok(mut out) = stdout_clone.lock() {
                    let _ = out.write_all(bytes.as_bytes());
                    let _ = out.flush();
                }
                thread::sleep(splash::FRAME_INTERVAL);
            }
        }));
    }

    let core = update::find_core();
    // Tell the core where this launcher is. The core cannot see it (the
    // managed launcher is not always beside the core), and Paseo needs an
    // absolute path to spawn Star from a GUI session whose PATH lacks the
    // install directory.
    let launcher = std::env::current_exe().unwrap_or_default();

    // Resume the exact session this instance was in before the launcher
    // restarted it. An explicit session wins over `--continue`, which would
    // otherwise resume whatever session happens to be newest.
    if let Some(session) = coord.take_session(pid) {
        args.retain(|arg| arg != "--continue" && arg != "-C");
        if let Some(index) = args
            .iter()
            .position(|arg| arg == "--session" || arg == "-s")
        {
            let end = (index + 1).min(args.len().saturating_sub(1));
            args.drain(index..=end);
        }
        args.push("--session".into());
        args.push(session);
    }

    let handshake = handshake::Handshake::new(pid);
    handshake.cleanup();

    // Bubble Tea falls back to COLUMNS/LINES when it cannot query the
    // terminal. Publish the size the launcher already measured so a console
    // that does not answer the query (a redirected stdout, some Windows
    // terminals) still lays the UI out for the real screen instead of
    // falling back to 80 columns and drawing everything in the left strip.
    let (columns, lines) = platform::console_size();

    let mut command = Command::new(&core);
    command
        .args(&args)
        .env("STAR_LAUNCHER_HANDSHAKE", "1")
        .env("STAR_LAUNCHER_PID", handshake.env_pid())
        .env("STAR_LAUNCHER_PATH", &launcher)
        // Whether this launcher owns the alternate screen it opened for the
        // splash. A second entry rebuilds the buffer at the size the window
        // had at launch on Windows Terminal (microsoft/terminal#20820) and
        // clears it on xterm, so the core must inherit the screen instead.
        .env("STAR_LAUNCHER_ALT_SCREEN", if splash { "1" } else { "0" })
        .env("STAR_UPDATE_DIR", coord.root())
        .env("STAR_LAUNCHER_TIME", launched_nanos.to_string())
        .env("COLUMNS", columns.to_string())
        .env("LINES", lines.to_string())
        .stdin(Stdio::inherit())
        .stdout(Stdio::inherit())
        .stderr(Stdio::inherit());

    // The launcher ignores Ctrl+C so it outlives the core and can print the
    // queued one-line results. The core must not inherit that: it is the
    // program the keypress is for, so it gets the default handlers back.
    #[cfg(unix)]
    unsafe {
        use std::os::unix::process::CommandExt;
        command.pre_exec(|| {
            platform::reset_interrupts();
            Ok(())
        });
    }

    let mut child = match command.spawn() {
        Ok(c) => c,
        Err(e) => {
            // Nothing was taken for a launch that never showed a splash.
            if splash {
                restore_terminal(&stdout);
            }
            eprintln!("failed to launch star-core: {e}");
            std::process::exit(1);
        }
    };

    if let handshake::Waited::CoreExited(code) = handshake.wait_ready(&mut child) {
        // The core went away before it took the terminal (Ctrl+C during the
        // splash, a crash, a failed launch). Stop painting the splash and
        // report its exit instead of waiting on a handoff that will never
        // come, which left the splash on screen with nothing listening.
        stop.store(true, Ordering::Relaxed);
        if let Some(animation) = animation {
            let _ = animation.join();
        }
        handshake.cleanup();
        if splash {
            leave_alt_screen(&stdout);
        }
        return code;
    }

    // Hold the banner for its full entrance. If the core booted slowly, the
    // banner simply keeps animating until the handoff.
    let remaining = splash::min_duration().saturating_sub(start.elapsed());
    if !remaining.is_zero() {
        thread::sleep(remaining);
    }

    stop.store(true, Ordering::Relaxed);
    if let Some(animation) = animation {
        let _ = animation.join();
    }

    // Leave the terminal in a state a program that just started expects, with
    // every mode we or a previous program may have set switched off, and do not
    // touch anything else.
    //
    // In particular this does not leave the alternate screen. The core takes it
    // over as it is, clears it with its own renderer and paints its first frame
    // from an empty model, so the splash is swapped for the UI within one
    // frame. Leaving and re-entering would show the shell while the core
    // starts, and a leave/enter pair is the pattern that lets a terminal restore
    // a stale buffer over a live screen.
    //
    // The core writes the same sequence for itself before its first frame, so
    // a launcher from an older release cannot colour or misplace a newer core's
    // UI, and vice versa.
    if splash {
        if let Ok(mut out) = stdout.lock() {
            let _ = out.write_all(term::HANDOFF);
            let _ = out.flush();
        }
    }
    handshake.signal_release();
    // A core that exits before rendering its first frame needs no wait: the
    // child.wait below reports why it went away.
    let _ = handshake.wait_rendered(&mut child);
    handshake.cleanup();

    let code = match child.wait() {
        Ok(status) => status.code().unwrap_or(0),
        Err(_) => 1,
    };

    // The launcher entered the alternate screen, so make sure it is the one
    // that hands the terminal back. This also covers a core killed before its
    // own renderer could run its shutdown path.
    if splash {
        leave_alt_screen(&stdout);
    }

    code
}

/// Install a new core version for the instance that asked to update.
///
/// The install writes a new versioned binary and flips the `current` pointer.
/// Other running instances keep the file they were started from, so they do
/// not need to pause or close. This instance reopens on the new version because
/// its core exited with `EXIT_INITIATOR`.
fn run_update(coord: &Coord, pid: u32) -> Result<(), String> {
    // If another instance already holds the lock it is doing this work
    // already; wait for its verdict rather than racing it onto the same file.
    if !coord.acquire_install_lock(pid) {
        coord.wait_for_result(coord::INSTALL_TIMEOUT);
        return Ok(());
    }

    coord.set_phase(coord::Phase::Installing);

    // Versioned installs never overwrite a running core, so no quiesce wait is
    // needed. Old windows continue on their old files; new windows read the
    // new pointer.
    let result = update::perform_update(&update::install_dir());

    match &result {
        Ok(_) => coord.set_phase(coord::Phase::Done),
        Err(error) => coord.set_phase(coord::Phase::Failed(error.clone())),
    }

    // Release only after the phase is published, so a follower that wakes up
    // never observes "nobody is installing" before the result is readable.
    coord.release_install_lock();
    coord.clear_request();
    clear_dir(&coord.root().join("acks"));

    result.map(|_| ())
}

fn clear_dir(dir: &Path) {
    if let Ok(entries) = std::fs::read_dir(dir) {
        for entry in entries.flatten() {
            let _ = std::fs::remove_file(entry.path());
        }
    }
}

/// Resolve the core to launch, downloading it first on a fresh machine.
///
/// Exits with a plain message (no splash) when there is nothing to run:
/// without network there is no core to fall back to, and starting the UI
/// would only fail more confusingly a moment later.
fn ensure_core(coord: &Coord, pid: u32) {
    if update::find_core().is_file() {
        return;
    }
    eprintln!("  First run — downloading the latest Star core (one-time setup)...");
    if coord.acquire_install_lock(pid) {
        let result = update::perform_update(&update::install_dir());
        coord.release_install_lock();
        if let Err(error) = result {
            eprintln!("  could not download star-core: {error}");
            eprintln!("  check your network connection and run `star` again");
            std::process::exit(1);
        }
    } else {
        // Another instance on this machine is already installing.
        coord.wait_for_result(coord::INSTALL_TIMEOUT);
    }
    if !update::find_core().is_file() {
        eprintln!("  star-core is still missing after setup; run `star` again");
        std::process::exit(1);
    }
}

fn main() {
    // Ctrl+C is the core's to handle. The launcher only survives it so the
    // queued desktop result can be printed once the core is gone.
    platform::ignore_interrupts();

    // The auto-update setting is answered by the launcher itself, before a
    // splash could take the screen and swallow the answer.
    let args: Vec<String> = std::env::args().skip(1).collect();
    if let Some(code) = auto_update_command(&args) {
        std::process::exit(code);
    }

    // Backups from a previous update could not be removed at the time because
    // this binary was still running. Nothing holds them now.
    let pid = std::process::id();
    let coord = Coord::new();
    // Best-effort cleanup of versions left by earlier launches. An old core
    // that is still running cannot be removed on Windows, so cleanup simply
    // leaves it for a later launch.
    update::cleanup_install(&update::install_dir());
    coord.register(pid);

    // Fresh machine, first run: no core on disk yet. Fetch it before the
    // splash so the user sees one setup pass instead of a launch error.
    ensure_core(&coord, pid);

    // A newer release is installed before the core starts, so this launch runs
    // it and no open session is interrupted. The desktop app moves to its own
    // latest release in the same startup pass.
    //
    // Only an interactive launch updates: a one-shot command (`star dirs`,
    // `star --version`) is scripted and must not wait on a download.
    if !is_one_shot(&args) {
        auto_update_core(&coord, pid);
    } else if is_acp_invocation(&args) {
        auto_update_core_in_background(coord.root().to_path_buf(), pid);
    }

    // Desktop installs in the background while the core boots. It never
    // blocks the terminal and never fails the launch.
    desktop::ensure_desktop_async();

    let mut rapid_updates = 0u32;
    let mut last_exit = Instant::now();

    loop {
        let exit_code = run_core(&coord);

        if exit_code != coord::EXIT_INITIATOR && exit_code != coord::EXIT_FOLLOWER {
            coord.unregister(pid);
            flush_desktop_messages();
            std::process::exit(exit_code);
        }

        if last_exit.elapsed() < RAPID_EXIT_WINDOW {
            rapid_updates += 1;
        } else {
            rapid_updates = 1;
        }
        last_exit = Instant::now();

        // Our core is closed, so this instance can install a new version
        // while every other instance keeps running its existing core.
        coord.ack(pid);

        if exit_code == coord::EXIT_INITIATOR {
            // A failed install must never take the session down with it: report
            // it and fall through to the relaunch below, exactly like a
            // follower, so the user keeps working on the current version.
            if let Err(error) = run_update(&coord, pid) {
                eprintln!("\r\n  star could not install the update: {error}");
                eprintln!("  continuing on the current version\r\n");
            }
        } else {
            // Someone else is updating. Bounded, so an updater that dies
            // mid-install cannot strand this instance with no terminal.
            coord.wait_for_result(coord::INSTALL_TIMEOUT);
        }

        if rapid_updates >= MAX_RAPID_UPDATES {
            coord.unregister(pid);
            coord.clear_request();
            eprintln!("\r\n  the update did not complete cleanly; stopping here\r\n");
            flush_desktop_messages();
            std::process::exit(1);
        }

        let mut out = io::stdout().lock();
        let _ = out.write_all(b"\x1b[?1049l\x1b[?25h\x1b[0m\x1b[r\x1b[H\x1b[2J");
        let _ = out.flush();
    }
}
