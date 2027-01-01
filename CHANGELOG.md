# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [2027.1.1.17] - 2027-01-01

### Changed
- **Tailscale 1.106.7** instead of 1.104.0, built in as before. Connections to devices with Tailscale 1.106 or later use a post-quantum key exchange (ML-KEM-768), and it contains the fixes of Tailscale's releases since September 2026. The login, the hostname and the URL stay the same, also after a rollback.
- Newer versions of five built-in libraries: encryption (x/crypto 0.62), system calls (x/sys 0.51), the SQLite driver, desktop notifications (dbus) and the tray icon.
- **Web app 1.0.1** with newer versions of DOMPurify (removes harmful code from documents), PDF.js, hls.js, marked and Vue. An update of CloudVault installs it too, if the web app is installed.

## [2027.1.1.14] - 2027-01-01

### Added
- **Progress pop-up**: tasks that take longer than a moment, such as an update or the installation of FFmpeg, open a pop-up with a progress bar. An update, a restart and the installation of the web app also show their steps. Esc closes it while the task continues in the background, and the result stays until you press Enter. Settings that restart the service show the progress in their own window.
- After an update the new version reports once that it is installed, and whether the service is already running it.

### Changed
- **Technical terms in the dashboard**: pages, rows, values and messages now use the technical terms, such as service, storage directory, LAN, listen address, Tailscale, transcoding and health check. The numbers of the rows, the keys, the commands with their flags, the names in the configuration file and the HTTP API are unchanged. The messages of the commands and the log use the same terms, so a script that searches them for a text may need an update.

  The names up to 2027.1.1.12 and the new ones:

  | Row or page | Before | Now |
  |---|---|---|
  | Page 1 | My Cloud | Overview |
  | Page 1, panel | What To Do | Action Required |
  | `[2]` | Files Folder | Storage Path |
  | `[3]` | Start CloudVault | Start Service |
  | `[4]` | Start With the PC | Start on Boot |
  | `[5]` | At Home | LAN Access |
  | `[6]` | Away From Home | Tailscale |
  | `[7]` | Open in the Browser | Open Web App |
  | `[8]` | Restart CloudVault | Restart Service |
  | `[9]` | Stop CloudVault | Stop Service |
  | `[11]` | Keep Deleted Files | Trash Retention |
  | `[12]` | Trash | Empty Trash |
  | `[13]` | Video Playback | Transcoding |
  | `[14]` | Hide Junk Files | Junk File Filter |
  | `[15]` | Browser Access | Web App |
  | `[16]` | Health and Logs | Diagnostics |
  | `[17]` | Set Up or Check | Setup Wizard |
  | `[18]` | Files at Once | Upload Workers |
  | `[25]` | Video Tools | FFmpeg Tools |
  | `[26]` | Stay Awake | Disable Sleep |
  | `[27]` | New Version | Update |
  | `[28]` | Look for Updates | Update Check |
  | `[97]` | Stop CloudVault and Exit | Stop Service and Exit |
  | `[98]` | Reset All Settings | Reset Configuration |

  `[1]` Master Password, `[10]` Storage Limits and `[99]` Uninstall CloudVault keep their names.

## [2027.1.1.12] - 2027-01-01

### Fixed
- **Logged out stays logged out**: a login that you ended by logging out counted again after a restart or an update of CloudVault, until 7 days after it began. Your browser forgets it, so that mattered only if somebody had copied it. Logins that you ended before this update may still count until then; a new password ends them all.
- **Changes that waited for a restart for ever**: with Files at Once on Automatic, My Cloud said "Changes wait for a restart" on many computers, and went on saying it after the restart. It was the number that CloudVault finds for this computer, which nobody had changed. Files at Once (`[18]`) now shows that number, and it stays in use when another setting is changed with `cloudvault config set`. `cloudvault config set upload_workers 2` switches Automatic off, as choosing a number in the dashboard does.
- **An update no longer looks stuck**: after the download New Version (`[27]`) went on saying 100% until your cloud had restarted with the new version. Now only the time runs on there, and Enter says what it is doing.

## [2027.1.1.8] - 2027-01-01

### Changed
- The README says how to fetch and start CloudVault, and the page of each release which file is for which computer.

## [2027.1.1.6] - 2027-01-01

The first version to download.

### Added
- **Operational Subcommand CLI (`internal/cli`, `cmd/cloudvault`)**:
  - Added script-friendly subcommands (`serve`, `status`, `start`, `stop`, `restart`, `reload`, `service`, `doctor`, `logs`, `tailscale`, `config`, `completion`, `install`, `version`, `help`) with `--json` output, POSIX exit codes (`0`/`1`/`2`), and automatic secret redaction in `config show`/`get` while keeping bare `cloudvault` as the interactive dashboard launcher and preserving all existing flags.
- **Linux, XDG, FHS & Desktop Integration (`internal/config/xdg.go`, `internal/termstyle`, `internal/assets`, `internal/system/desktop_assets.go`, `docs/cloudvault.1`)**:
  - Completed XDG Base Directory support (`XDG_DATA_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME`, `XDG_RUNTIME_DIR`), `NO_COLOR` & TTY detection for ANSI output, embedded `cloudvault(1)` man page, SVG icon, `.desktop` entry, and Bash/Zsh/Fish shell completions automatically managed during install/uninstall, plus an Arch Linux `packaging/arch/PKGBUILD`.
- **Stronger Systemd Integration & Unix Control Socket (`cmd/cloudvault/sdnotify.go`, `cmd/cloudvault/control_socket.go`, `internal/system/unit_user.go`, `internal/api/localapi`)**:
  - Added `WatchdogSec=30s` with `WATCHDOG=1` heartbeats and live `STATUS=`, zero-drop `SIGHUP` live configuration reload (`ExecReload=/bin/kill -HUP $MAINPID`), additional Go-safe unit sandboxing directives, and opt-in rootless `systemd --user` service support (`--user`).
  - Added a `0600` local Unix domain control socket at `$XDG_RUNTIME_DIR/cloudvault/control.sock` enforcing both `SO_PEERCRED` same-UID verification and HMAC Bearer tokens, with transparent loopback TCP fallback in `localapi`.
- **My Cloud, the first page of the dashboard**: whether your cloud runs, how much room is left, the addresses that work now and why another does not, and What To Do, which names what is wrong and leads to the row that puts it right.
- **A new computer is set up in one window**: CloudVault opens in Set Up, says what will happen, and after one Enter asks for the password and the disk. It then installs itself with its service, the command and the menu entry, starts, opens the firewall for your home network, installs the video tools, and ends with the address and a code for the phone. Before that it says which port it uses and who can reach it, and warns on a rented server and when root starts it.
  - `[17]` Set Up or Check (`u`) shows later whether all of it still works, and puts right what does not.
  - `[25]` Video Tools installs ffmpeg and poppler with apt, dnf, zypper or pacman. That waits for another program that is installing something (apt, dnf, zypper), and goes on when you log out.
  - `[26]` Stay Awake keeps the computer from going to sleep.
  - Files Folder offers the disks of this computer with their free room, and makes a folder on one that only root may write on.
  - The firewall is opened and closed in firewalld too, not only in ufw. Uninstalling closes it again.
- **Finished programs, built on GitHub** for ordinary computers and small ones (arm64), as one file that runs on every Linux and is signed ([`docs/releasing.md`](docs/releasing.md)).
- **The web app is installed when you want it**: Set Up has a step for it, ticked from the start, and `[15]` Browser Access installs, switches off, updates and removes it. For scripts there is `cloudvault webapp install|remove`.
  - It is downloaded from github.com, and only the version that goes with this CloudVault is used: any file with another fingerprint is thrown away. A download that breaks off changes nothing.
  - The server notices without a restart. Until the web app is there, browsers get a page that says where to install it, and My Cloud says so, too; after an update the one of before goes on. VaultDrive works all the time.
  - `cloudvault status` and `cloudvault doctor` say how it stands. Reset All Settings keeps it, and an uninstall removes it.
  - A service that is installed anew knows a data folder that you have moved with `XDG_DATA_HOME`. If you have, run `cloudvault service install` once.
- **CloudVault says when there is a new version, and installs it when you say yes**: What To Do on My Cloud, the top line of the dashboard, a yellow dot on the icon beside the clock with one notification for each version, and `cloudvault update --check` say it. `[27]` New Version and `cloudvault update` say what is new and how large it is, and install it with the web app that goes with it. That needs no password, and only a version with the right signature is taken.
  - When the new version does not start, or does not go on answering, the one before comes back by itself, also when the computer went off in the middle, and it can be installed again.
  - The server looks once a day and sends nothing about you. `[28]` Look for Updates (`update_check`) switches it off.
  - A CloudVault from a package of the system, or built from its source, says only that there is a new version, and what to do.
- Scripts set the password with `cloudvault config set master_password -`, which reads it from standard input.

### Fixed
- **Your files are not kept among CloudVault's own settings and data**: Files Folder, `cloudvault config set storage_dir` and `trash_dir`, `--dir` and `--trash-dir` refuse such a folder, and one around it, such as the whole home folder. Who logs in could have read the settings there, and an uninstall would have deleted files.
- **Changes to remote access no longer hang**: a node that was still starting, or waited for its login, did not stop, and neither did two changes at once, such as a setting in the dashboard and a command. Then the server did not stop either. Now one change comes after the other, and a shutdown comes to its end, whatever hangs: within 13 seconds, or a minute when the server restarts itself.
- **A login no longer switches remote access on again** after somebody has switched it off, and one that is given up the moment it is approved, or cannot be saved, leaves no node running that the settings do not know of.
- **The address for outside is the one that is served**, with `https` or `http` as it is, and there is none while nothing is served. When the Tailscale account gives out no certificate, What To Do says what helps, and the address comes without a restart once HTTPS is switched on there.
- The dashboard shows whether remote access is on as the running server says, not as the settings file does. `cloudvault reload` writes to the log when a change to remote access waits for a restart.
- Monitor shows no address while remote access is off or the server is stopped: it showed that of the computer's own Tailscale, which need not lead to CloudVault. `cloudvault tailscale url` prints only an address that is served.
- A setting that the running server refuses, or cannot save, changes nothing and is no longer reported as done.
- **What was changed shows in its row**: Storage Limits says how much is kept free too, Files Folder on which disk the folder is, Who Can Connect another address or port, and a setting that waits for a restart what was chosen. My Cloud and Trash no longer show the numbers of the folder of before for half a minute.
- **Deleted files are kept as long as "Keep Deleted Files" says**: a new number of days takes effect at once, without a restart, and more days also count for what is in the trash already. No file goes before the date it was given when it was deleted.
- **A settings file that is damaged or gone never means default settings**: CloudVault names the line and what to do, changes nothing, and does not start as a new, empty cloud. A running server keeps the settings it has. Reset All Settings and an uninstall still allow a fresh start.
- **A missing disk is no empty cloud**: a storage folder that was served or chosen before and is gone, empty all of a sudden, or has another cloud in its place, is not made anew. The server does not start and says what to do; so do Start CloudVault, Files Folder, `cloudvault status` and `cloudvault doctor`. The folders that were served are noted in `$XDG_STATE_HOME/cloudvault/served-folders.json`. A cloud that never held a file does not shut out the disk with your files when that comes back, and a trash on a disk of its own is looked for in the same way. A newly installed service tries for five minutes, for a disk that comes late.
- **A restart does not stop a server that could not start again**: settings, password, folder and port are looked at first, also for a new version. When a restart fails all the same, it is said that nobody can reach CloudVault.
- **A new storage folder takes its trash along**, also with `cloudvault config set storage_dir` and `--dir`, and deleted files that stay in the old trash are named.
- **`cloudvault config set` tells the running server**, or says that a restart is needed, and checks a listen address as the dashboard does.
- **Start CloudVault works on a new machine**: it installs the service when there is none. The system-wide install no longer starts the server before there is a password.
- **The firewall rows say only what is known**: "Not checked" where only the administrator may read the rules, and "Open for another network" for rules that are not for the network of today. The order of the rules, denials and the network card count, for each home network, and no rule is added behind one that shuts it out. Closing the port names the rules that somebody else made, and fails when one still opens it.
- **Closing the port takes back every firewall rule that CloudVault made**, also for an earlier port and after a reset. VPNs, containers and virtual machines no longer count as a home network; a bridge, bond or VLAN over a real card does.
- **Another program on the port is not taken for CloudVault**, and neither is the CloudVault of another account: the dashboard, the tray and the commands ask who answers, and nothing is installed while the port is taken. The service of another account is neither changed, started nor stopped.
- **CloudVault runs on Fedora and openSUSE**: its service starts there, where the system does not let a service run a program from a home folder. Start CloudVault renews a service file of an older version. Videos are converted with OpenH264 where ffmpeg has no libx264. When it has neither, or cannot read the format of a video, such as HEVC there, CloudVault says so.
- After Reset All Settings the running server, which lets nobody in, shows as waiting for a restart.
- The question for the administrator password names the account whose password it is: on openSUSE that is root.
- `cloudvault start`, `stop` and `restart` ask for the administrator password when they need it, instead of failing.
- **Stop CloudVault asks first**, also by its key `x`.
- **Two actions on the service no longer run at once**, neither in the dashboard nor with the command line, which waits. A password prompt that nobody answers holds up nothing.
- **A service of your own account** (`--user`) is started, stopped and restarted as such, without sudo.
- Who Can Connect refuses addresses the server cannot listen on and ports that another program uses, and public addresses are not shown as at home.
- Replacing the Tailscale login no longer shows the old one as done, and `r` no longer throws the new one away. A login that nobody approved in time leaves no link behind that would still work.
- Switching the web app off also reaches a server that still listens on its old address.
- An account that is kept by a company or by systemd-homed, and not in `/etc/passwd`, gets a service that starts; with `sudo`, CloudVault is no longer set up for root in its place.
- Uninstalling no longer says that files were deleted when their disk is not connected, and removes nothing when the password is refused or the service cannot be removed. The folder it deletes is the one that was named in the question, whatever the settings say by then.
- An uninstall leaves the command, the menu entry and Stay Awake to the CloudVault of another account on this computer.
- Files at Once offers no more than can be used: on a computer with two cores and a hard disk it offered three.
- A video that is converted starts sooner: the browser waited for up to 250 pictures.
- `cloudvault doctor` works while the server is stopped, the arrows of the traffic graph match the figures, and the manual and the bash completions name the setting `debug`.

### Security
- **Remote access is off when it is switched off**: if you had saved a Tailscale auth key, a running CloudVault went on being reachable, with the master password, from the devices in your Tailscale network after you turned remote access off, until its next restart, although the dashboard said "off"; and logging out logged in again by itself, so Log Out now removes the saved key too.
- **P0 Auth, Storage, Media, OS & Web Hardening**:
  - Enforced strict canonical base64url decoding on session tokens (`base64.URLEncoding.Strict()`), bounded login JSON payloads with `http.MaxBytesReader`, capped Argon2id concurrency cleanly with context awareness, and hardened token revocation.
  - Closed remaining `os.Root` bypasses (`syncTree`, trash restore, ZIP archive `.cache`/`.trash` exclusion, validated trash manifests), and added `-protocol_whitelist file` on all `ffmpeg`/`ffprobe` invocations to prevent playlist/SSRF attacks.
  - Hardened systemd unit rendering against newline injection, fixed graceful shutdown ordering (waking long-poll watchers cleanly), and hardened Markdown HTML sanitization (`@/dom/sanitize`) and logout state/localStorage cleanup in the web app.

### Performance
- **Backend 10x CPU, Memory & I/O Optimizations (`internal/auth`, `internal/storage`, `internal/api`, `internal/media`, `internal/system`, `internal/diag`)**:
  - Cached derived HMAC signing keys via `atomic.Pointer`, switched to stack-buffered base64/hex decoding and lock-free `revokedCount` fast path (`CheckSessionToken` -71% latency, -91% allocations).
  - Replaced multi-syscall metadata walks with single-syscall `unix.Statx(dirfd, ...)`, stack xattr buffers, lock-free `atomic.Pointer[config.Config]` snapshots, pooled `responseRecorder`, zero-syscall request IDs, and direct domain batch dispatch (`POST /api/fs/batch` with zero synthetic HTTP requests or double JSON round-trips).
  - Added `FICLONE` CoW reflinks / zero-copy `copy_file_range`, single-barrier `syncfs(2)` tree sync, incremental quota tracking on trash/restore, demand-driven change journal flushing (0% idle CPU), SQLite `itemindex` PRAGMA & index tuning, memoized catchup paths, cached `ffprobe`/GPU detector, and TTL-cached host/firewall/health probes.
- **Frontend Performance & Modern API Contracts (`web/src`)**:
  - Upgraded `api/client.ts` with `AbortSignal` cancellation, structured `ApiError` (`code`/`requestId`), non-JSON response validation, single-call `POST /api/fs/batch` trashing, `If-Match` concurrency headers, and resumable chunked uploads (`Upload-ID`/`Upload-Offset`/`Upload-Length`) for large files.
  - Switched `rawItems`/`trashStore.items`/CSV rows to `shallowRef`, pre-compiled `Intl.Collator`, atomic `Set` selection updates, O(1) upload queue claiming & O(N) `UploadHUD` bucketing, `matchMedia` layout detection, zero-dep virtual scrolling (`useVirtualWindow`) for large folders/trash/CSV tables, RFC 4180 CSV parsing, and complete PDF.js/HLS.js lifecycle teardown.

### Changed
- **The web app is no longer a part of the program** and has a repository of its own, [cloudvault-web](https://github.com/CeeSmag/cloudvault-web). The program is 40 MB instead of 47, and only Go is needed to build it. After an update from a CloudVault with the web app in it, browsers get a page that says that it is not installed, until you install it: My Cloud says so and leads there. VaultDrive goes on working.
- `cloudvault install` and `--install` ask nothing any more: the install menu and the password question in the terminal are gone, and the window Set Up has their place.
- `sudo cloudvault` does not open the dashboard any more, because its settings would be in the home of root. CloudVault asks for the administrator password itself.
- **The dashboard speaks plainly**: names, help, questions and messages say what a thing is, what happens and what to do. The pages are My Cloud, Settings, Monitor and Appearance. Commands and settings keep their names. Rows keep their numbers, but for Reset All Settings, which is `[98]` and no longer `[17]`. New names:
  - `[1]` Master Password, `[2]` Files Folder, `[3]` Start CloudVault, `[4]` Start With the PC, `[5]` At Home, `[6]` Away From Home, `[7]` Open in the Browser, `[8]` Restart CloudVault, `[9]` Stop CloudVault, `[13]` Video Playback, `[14]` Hide Junk Files, `[15]` Browser Access, `[16]` Health and Logs, `[18]` Files at Once.
  - After a new password, folder or address the dashboard offers the restart that it needs, and My Cloud says what still waits for one.
  - Who Can Connect is a choice, your home network or this computer only, instead of an address to type; that still works too.
- **The dashboard runs on dashygotui v0.7.1**, and its rows and windows work alike:
  - A start, a restart, a stop, emptying the trash and Reset All Settings go on to their end when you leave the dashboard or close the terminal. When one fails, a pop-up says why and `r` tries again.
  - New row `[97]` Stop CloudVault and Exit, which is also `Ctrl+Q`.
  - The master password is typed twice and has at least 8 characters; existing ones keep working.
  - The firewall row is a list with "Open for your home" and "Closed": what was chosen is done, also when it is tried again. Video Playback and Files at Once are one list each.
  - Closing the Tailscale login no longer cancels it; the row shows the link again. The QR code needs less room, and `y` copies the link.
  - A storage limit that does not fit is refused where it is typed.
  - Recent errors, health checks and active streams are lists; Enter shows all of one. The monitor scrolls on a small terminal, and nothing is claimed before the first look.
  - At the command line, messages name the command to use in place of a row number.
- **Files Folder asks before it saves another folder (`internal/dashboard/addons/storagefolder_opt.go`)**: selecting a folder shows its full path, says that it is used from the next restart and that files in the current folder are not moved, and saves only after "Use it".
- **Architecture Decomposition, Unambiguous Naming & Tightened QA Gates**:
  - Extracted `internal/fsatomic`, split `internal/media/hls.go` into cohesive session/ffmpeg/playlist/manager files, isolated upload registries per `storage.Storage` instance, and decomposed all 40+ Go complexity hotspots to pass strict `gocyclo <= 15` / `gocognit <= 25` in `.golangci.yml`.
  - Decoupled all `.vue` components from `@/api/client` (enforced by ESLint `no-restricted-imports`), replaced generic `web/src/utils/`, `components/common/`, and `test/helpers.ts` with domain-specific `format/`, `dom/`, `upload/`, `components/ui/ModalDialog.vue`, and `test/harness.ts`, and removed stuttering Go symbol names (`auth.Status/Result`, `system.Profile/Evaluate`, `tray.Start/StopAll`, `logbuf.Entries/Issues/ActiveStreams`).
  - Expanded mutation testing targets (`internal/api`, `internal/storage`, `internal/fsatomic`, and Web stores/API/composables) and hardened `scripts/{build,smoke-test,status,qa-load}.sh` and `web/scripts/check-bundle.mjs`.

### Changed (Earlier)
- **Terminal dashboard on dashygotui v0.6.3 (`internal/dashboard`)**: the in-tree dashboard engine (`internal/tui`) is replaced by the dashygotui library. `internal/dashboard/dashboard.go` is the frame, and every feature is one file in `internal/dashboard/addons/`, placed by the map (`addons.go`, `*_map.go`). The tabs, numbers and keys are the same; the differences you can see:
  - The Theme tab has the library's spacing menu (`[19]`), colour theme picker (`[20]`), refresh rate (`[21]`), display mode (`[22]`, Unicode or the Linux-console set), background (`[23]`) and transparent background switch (`[24]`); all of them are saved in `~/.config/couldvault-config.json` (new there: `dashboard_interval_ms`, `dashboard_glyphs`, `dashboard_background`, `dashboard_background_before_transparent`).
  - `[11]` Keep Deleted Files is now between 1 and 3650 days (it had no upper limit).
  - Sizes are written like `20.0 GB` instead of `20 GB`.
  - The Tailscale login pop-up shows "Logged in as ..." when the login is approved and closes with `Esc`, instead of closing by itself.
  - `[6]` Save Diagnostic Report says where the file was written in the footer instead of a pop-up.
  - An unbound key shows a "Nothing on this key" footer hint again (`Config.OnUnboundKey`).
  - In a window or view (Diagnostics, live logs, …), `q` backs out like Esc; it still quits from a tab page (dashygotui v0.6.3).
- **Docs reorganised**: `README.md` is for people (install, dashboard, config, flags), `CLAUDE.md` for agents (commands and the project map, with `AGENTS.md` pointing at it), `RULES.md` holds the rules; each says its part once. Removed what is done or no longer needed: `CONTRIBUTING.md`, `docs/SOFTWARE_ENGINEERING_PLAN.md`, `docs/item-ids-plan.md` (item IDs are built; `docs/client-api.md` documents them), `docs/handoff-client.md` (the integrity work is done; its wire details are in `docs/client-api.md`), and the GitHub issue and pull request templates (the repository takes no pull requests).
- **The dashboard's backend moved into the domain packages**: metrics, service control, self-repair, the installer and the uninstaller to `internal/system`; Tailscale status and actions to `internal/tailscale`; the health report and journal to `internal/diag`; the client of the local server API to the new `internal/api/localapi`; the dashboard's settings store to `internal/config` (`DashboardStore`). The firewall and the dashboard's actions now always run `sudo -n` after the password was asked once, and the uninstaller's sudo and pacman calls go through the same stubbable runner (`TestMain` stubs them).

### Security
- **Go toolchain 1.27.4 (`go.mod`)**: builds use Go 1.27.4, which fixes GO-2026-6859 (an HTTP/1 server crash from a `MaxBytesReader` header race in `net/http`).
- **Argon2id Master Password Hashing (`internal/config/password.go`, `internal/config/config.go`)**:
  - Replaced plaintext `master_password` storage in `~/.config/couldvault-config.json` with salted Argon2id hashes (`$argon2id$v=19$m=65536,t=1,p=4$<salt>$<key>`). Existing plaintext passwords in config files or CLI `--password` overrides are automatically hashed.
  - Restricted `Authorization: Bearer`, `X-CloudVault-Token`, and `X-API-Key` headers to signed session tokens only so raw passwords are never sent or logged in API headers. Local dashboard service calls (`internal/tui/os_service.go`) now mint short-lived signed session tokens.
- **Session Token Nonces, Logout Revocation & Password-Bound Signing (`internal/auth/auth.go`, `internal/api/auth.go`, `internal/api/system.go`)**:
  - Added 128-bit cryptographic nonces (`session:<nonce>:<expires>`) so tokens issued within the same second are always distinct.
  - Bound HMAC session signing keys to the active master password hash (`effectiveSecret`), immediately invalidating all existing session tokens whenever the master password changes, and rotated the session secret on `/api/system/reset`.
  - Added server-side token revocation (`Manager.RevokeToken`) wired to `POST /api/logout` so logged-out tokens cannot be reused before their 7-day expiry.
  - Hardened `SessionKeyPath()` fallback to use `os.UserConfigDir()` or a UID-scoped path in `os.TempDir()` (`0600`) instead of the current working directory when `$HOME` is unset.
  - Added automatic pruning of expired IP entries in the failed-login rate limiter (`RecordFailedLogin`).
- **Kernel-Enforced Symlink Containment via `os.Root` (`internal/storage/paths.go`, `internal/storage/storage.go`, `internal/api/raw.go`, `internal/api/media.go`)**:
  - Attached an `*os.Root` handle (`os.OpenRoot`) to `storage.Storage` and routed file opens, stats, reads, copies, and zip archiving through `*os.Root` (`Open`, `OpenFull`, `StatFull`, `LstatFull`), closing TOCTOU symlink race windows between `SafePath` validation and file access.

### Changed
- **First-run install prompt (`cmd/cloudvault/install.go`)**: option `[1]` (and the default) is now install for the current user (`~/.local/bin`), marked Recommended; system-wide install is `[2]`.

### Fixed
- **Uninstall no longer touches system Tailscale (`internal/system/uninstall.go`)**: CloudVault uses an embedded tsnet node, so uninstall stopped calling `systemctl` on `tailscaled`, running the `tailscale` CLI, or offering to remove the pacman Tailscale package. It still deletes `~/.config/cloudvault-tsnet` with the other settings.
- **Logout, Argon2id and `--password` follow-ups (`internal/auth/auth.go`, `internal/config/password.go`, `cmd/cloudvault/main.go`)**:
  - `POST /api/logout` only remembers a token this server signed and that has not expired; before, the public route stored any token-shaped string with the expiry it claimed, so the revocation list could be grown without bound.
  - At most two Argon2id password checks (64 MiB each) run at once, so a burst of parallel logins or Basic-auth requests cannot take gigabytes of memory, and a session token sent as a Basic-auth password is checked as a token before any password hash runs.
  - A `--password` that matches the saved password keeps the saved hash instead of re-hashing it with a new salt on every start, so dashboard calls to a server started that way are no longer refused and sessions survive a restart.
- **Absolute symbolic links inside the storage folder (`internal/storage/paths.go`, `internal/api/raw.go`, `internal/api/fs.go`, `internal/api/media.go`)**:
  - `os.Root` refuses every absolute symbolic link, so since the move to `os.Root` a link made with `ln -s /full/path/inside/storage` disappeared from listings and could not be opened. Such a link is resolved and opened through the root again when it points inside the storage folder (links to outside stay refused), keeps its own name in listings and downloads, and the image-thumbnail fallback now serves the original through the root instead of by path.
- **CI: `TestOpsByID_StaleWithoutXattrsUsesTheInode` (`internal/api/ops_by_id_test.go`)**: the replacement file is created before the old one is gone, so ext4 cannot hand it the old inode number (the test failed on every GitHub run since 2026-10-31).
- **5xx Error Cause Logging (`internal/api/middleware.go`, `internal/api/upload_spool.go`)**:
  - Updated `WriteFSError`, `WriteErrorCodeErr`, `failUpload`, and `failVerify` so every `5xx` response logs its underlying `err` with `request_id` via `diag.LogError`.
- **Strict Linux-Only Codebase (`internal/tray/`, `internal/tui/os_browser.go`)**:
  - Removed `internal/tray/tray_other.go` and non-Linux (`darwin`/`windows`) browser-probing branches in `internal/tui/os_browser.go` so the codebase is 100% Linux-only without half-done cross-platform stubs.

### Changed
- **Modularized Upload, Storage & Entrypoint Files (`internal/api/upload*.go`, `internal/storage/*.go`, `cmd/cloudvault/*.go`, `internal/api/media.go`)**:
  - Decomposed `handleResumeUpload`, `handleThumbnail`, `main`, and `runServer` into focused helper functions.
  - Split `internal/api/upload.go` into `upload.go` (multipart upload flow), `upload_resume.go` (resumable session status, abort, and chunk handling), and `upload_spool.go` (spool writer, space reservation, and declaration helpers).
  - Split `internal/storage/storage.go` into `storage.go` (core struct, metadata, and directory listing), `copy_move.go` (`Copy`, `CopyMultiple`, `Cut`, `CutMultiple`, and tree copy helpers), and `ops.go` (`Mkdir`, `CreateFile`, `Rename`, `RemovePermanently`, `SetTimes`, `ReadFile`, `WriteFile`, `Search`, and `WriteZipArchive`).
  - Extracted server lifecycle and signal handling from `cmd/cloudvault/main.go` into `cmd/cloudvault/server.go`.
  - Moved `ITEM_IDS_PLAN.md` and `HANDOFF_CLIENT.md` into `docs/item-ids-plan.md` and `docs/handoff-client.md`, and updated `CLAUDE.md`, `HANDOFF.md`, and `README.md` to match the current codebase.
- **Tailscale Status Connected Clients Display (`widget_ts_status.go`, `tailscale.go`, `system.go`)**:
  - Enhanced the `Peers` row in the `Tailscale status` widget on Page 1 (Monitor) to display the live count and hostnames of active WireGuard clients directly communicating with CloudVault.
- **Option [15] Web App Toggle on Page 2 in Settings (`opt_webapp.go`, `spa.go`, `system.go`)**:
  - Added menu option `[15] Web App` and `--webapp=true|false` CLI flag to dynamically enable or disable the browser SPA while keeping all `/api/*` and `/files/*` endpoints active for native clients.
- **Decoupled Zero-Edit TUI Architecture &Unified Telemetry Engine (`internal/tui`)**:
  - Restructured `internal/tui/addons` into self-registering pages (`page1_monitor.go`, `page2_setup.go`, `page3_theme.go`), widgets (`widget_*`), sections (`sec_*`), options (`opt_*`), and components (`comp_*`), with `btop`-aligned adaptive waveform scaling and Linux TTY CP437 fallbacks (`de_monitors.go`).
- **Permanent Item IDs, Addressing by ID & Index Catch-Up (`internal/storage/itemids*.go`, `internal/storage/itemrefs.go`, `internal/api/itemrefs.go`)**:
  - Assigned permanent, opaque IDs (`item-ids`, `item-ids-durable`, `vault_id`) stored in `user.cloudvault.id` xattrs and `<storage>/.cache/index/items.db`.
  - Added `ops-by-id` support across all filesystem routes and batch operations, rescan move/copy detection with IDs, and `GET /api/fs/changes?catchup=1` (`feed-catchup`) for clients behind the 50,000-event journal ring.
- **Change Journal, Cheap 304 Listings, Persistent Idempotency, Batch Ops & Safe Replace (`internal/storage`, `internal/api`)**:
  - Added persistent change journal (`<storage>/.cache/journal/changes.log`, `changes-feed`, `event-origin`, `dir-seq`), listing ETag cache (`listcache.go`), background folder rescan (`rescan.go`), 24-hour persistent `Idempotency-Key` store (`idempotency-persistent`), `POST /api/fs/batch` (`batch-ops`), `GET /api/fs/tree` (`tree-listing`), `POST /api/fs/stat` (`batch-stat`), serialized namespace lock (`nsMu`) with directory `fsync` durability, and trash-backed safe replacement (`safe-replace`, `trash-restore-info`).
- **Storage Limits, Hardware Upload Evaluator & Damage Detection (`internal/storage/quota.go`, `internal/storage/checksum.go`, `internal/system/hardware_eval.go`)**:
  - Added configurable storage cap and disk reserve (`storage-limit`, minimum 500 MB reserve), automatic upload worker tuning (`[18] Upload Workers`), resumable upload session takeover (`upload-takeover`), and xattr-backed silent corruption detection (`damage-detection`).
