# Star Desktop: start clean on Windows

Issue: [#51](https://github.com/GenLabsAI/star/issues/51).

This page has one purpose: remove whatever desktop app is installed now, and
end with **Star Desktop** and nothing else. It also says plainly what is
missing before there is a normal installer download.

## What is installed today

`star` installs Star Desktop for you, per user, with no admin rights. Until the
white-label work landed, that install came from the old app's releases and was
called **Paseo**:

| What a user sees | Old install (what `star` put there before #51) | Star Desktop (what the code asks for now) |
| ---------------- | ---------------------------------------------- | ----------------------------------------- |
| Start Menu entry | `Paseo.lnk` | `Star Desktop.lnk` |
| Window title | Paseo | Star Desktop |
| App name in the apps list | Paseo | Star Desktop |
| Uninstall entry | Paseo | Star Desktop |
| Publisher | Mohamed Boudra | GenLabs |
| Executable | `Paseo.exe` | `Star Desktop.exe` |
| Install folder | `%LOCALAPPDATA%\Programs\Paseo` | `%LOCALAPPDATA%\Programs\Star Desktop` |
| Shortcut icon | Paseo mark | star mark (`assets/icon.ico`, built by `assets/brand/build-app-icons.mjs`) |
| App id (not shown) | `sh.paseo.desktop` | `sh.paseo.desktop` (kept: it is the upgrade identity) |

Two things kept the old app alive after the rename:

1. The launcher looked up the release **before** it removed the old install. The
   Star releases publish no desktop installer, so the lookup failed and the
   cleanup never ran.
2. The cleanup deleted a `Paseo` *folder* under Start Menu > Programs. The old
   app wrote `Paseo.lnk`, a *file* beside it, so the menu entry stayed.

Both are fixed in `launcher/src/desktop.rs`: the old app is removed first, the
bare `Paseo.lnk` is removed, and the new shortcut is
`Programs\Star Desktop.lnk` — the same path the installer writes, so the menu
holds one entry, not two.

## Remove and install, by hand

Run this in Windows PowerShell. It removes the old app, its shortcut, its
registry entry and its folder, then puts the latest `star` in
`%USERPROFILE%\bin`.

```powershell
# 1. Stop the old app.
Get-Process Paseo -ErrorAction SilentlyContinue | Stop-Process -Force

# 2. Run its own uninstaller, silently (this is what the launcher runs).
$old = "$env:LOCALAPPDATA\Programs\Paseo"
$uninstaller = Get-ChildItem $old -Filter "Uninstall*.exe" -ErrorAction SilentlyContinue |
  Select-Object -First 1
if ($uninstaller) { Start-Process $uninstaller.FullName -ArgumentList "/S" -Wait }

# 3. Remove what the uninstaller can leave behind.
Remove-Item "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Paseo.lnk" -Force -ErrorAction SilentlyContinue
Remove-Item "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Paseo" -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item $old -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\sh.paseo.desktop" -Recurse -Force -ErrorAction SilentlyContinue

# 4. Install the latest star (launcher + core) into %USERPROFILE%\bin and
#    add that folder to the user PATH.
Invoke-WebRequest "https://raw.githubusercontent.com/GenLabsAI/star/main/star-install.ps1" -OutFile "$env:TEMP\star-install.ps1"
powershell -ExecutionPolicy Bypass -File "$env:TEMP\star-install.ps1"
```

Open a **new** terminal so it picks up the PATH entry, then run `star`.

`star` removes the old app on its own too, and writes a `Star Desktop.lnk`
entry. It will say one line telling you what it did, or why it could not. If
the background install fails, finish it by hand in one step:

```powershell
star desktop --install
```

It installs or updates Star Desktop from the latest release and prints one
line with the result. Read `%USERPROFILE%\bin\desktop.log` for the details.
If the release has no Star Desktop installer yet, the command says:

```text
  Star Desktop setup failed: the latest Star release has no Star Desktop installer yet, so Star Desktop cannot be installed
```

## Windows installer status

## Windows installer status

Releases up to `v0.1.253` publish `star-windows-amd64.zip`, which holds
`star.exe` and `star-core.exe` only. The release workflow now builds the
patched Electron app on Windows and uploads `Star-Desktop-Setup-<version>-x64.exe`
and `latest.yml`, so both the launcher and the app's own updater can install an
update. That asset first appears in the release after this workflow change.
The build is unsigned by decision, so Windows SmartScreen can warn on first run.

If the release has no Star Desktop installer, `star` reports that the latest
release has no installer and keeps any app already installed. Run
`star desktop --install` to finish the install by hand in one step.

## Use Star Desktop today (build it once)

You need Git, Node.js 20 or later, and npm. This builds the same installer the
launcher installs; it takes about ten minutes on a laptop.

```powershell
$starRepo = "$env:USERPROFILE\star"      # where this repository is
$work     = "$env:TEMP\star-desktop-build"
git clone https://github.com/getpaseo/paseo.git $work
Set-Location $work
git checkout 6d9c2f71d92937a95bd2309d6f8e924eb20ef4e6
Get-ChildItem "$starRepo\patches\00*.patch" | Sort-Object Name |
  ForEach-Object { git apply $_.FullName }
npm ci
npm run build:desktop -- --publish never --win --x64
```

The installer lands in `packages\desktop\release`. Install it through `star`,
which is the same path a normal download takes — it runs the installer with
`/S`, records the version and writes the Start Menu entry:

```powershell
$setup = Get-ChildItem "$work\packages\desktop\release" -Filter "Star-Desktop-Setup-*.exe" |
  Sort-Object LastWriteTime -Descending | Select-Object -First 1
$env:STAR_DESKTOP_INSTALLER = $setup.FullName
star desktop --install
```

Then start it from the Start Menu: the entry says **Star Desktop**, the window
title says **Star Desktop**, and Apps & Features lists **Star Desktop**
published by **GenLabs**.

## Check that it is clean

```powershell
Get-ChildItem "$env:APPDATA\Microsoft\Windows\Start Menu\Programs" -Filter "*.lnk" |
  Where-Object Name -match "Paseo|Star" | Select-Object -ExpandProperty Name
Get-ItemProperty "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\sh.paseo.desktop" |
  Select-Object DisplayName, Publisher, DisplayVersion, InstallLocation
Get-ChildItem "$env:LOCALAPPDATA\Programs" -Directory |
  Where-Object Name -match "Paseo|Star" | Select-Object -ExpandProperty Name
```

Expected: one shortcut, `Star Desktop.lnk`; `DisplayName` `Star Desktop`; one
folder, `Star Desktop`. No line says Paseo.
