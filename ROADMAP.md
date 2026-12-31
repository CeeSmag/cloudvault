# What comes later

The goal: CloudVault sets a fresh Linux computer up from 0 to 100, so that it is a cloud of your own.
What is done is in [`CHANGELOG.md`](CHANGELOG.md); what the dashboard library lacks is in
[`GAPS.md`](GAPS.md). This is what is still missing, the most useful first. Nothing here is promised or
begun.

1. **A download that is ready to run.** Today the program has to be built first. Wanted: signed releases
   for each version, and one command that fetches and starts it.
2. **Backup.** There is one copy of the files. Wanted: a second copy that CloudVault makes by itself, on
   another disk, another computer or a storage service, encrypted and with older versions, that is checked
   and can be brought back. RAID does not replace it: what is deleted on one disk is gone from both.
3. **Updating itself.** Today a newer version is started by hand. Wanted: it says that there is one, and
   installs it when asked, with the way back if the new one does not start.
4. **Preparing disks.** Only disks that are mounted already are offered. Wanted: format and mount an empty
   disk, for good, after a question that names what would be lost.
5. **Accounts.** There is one password for everything. Wanted: several people, each with their own files,
   and folders that they share.

## Smaller things

- The player in the browser shows why a video cannot be converted; the server says it already.
- The day on which the login for remote access runs out, before it does.
- `cloudvault doctor` names the video formats that ffmpeg cannot read.
- A service of an account of its own (`--user`) starts only when that person logs in: to start it with the
  computer (`loginctl enable-linger`) can need the administrator.
- `cloudvault status` and `start` with `sudo` look into the home of root, and not into yours.
- After a reset, Away From Home counts as in order though it is off.
- Uninstalling the CloudVault of an account that may not use `sudo`, when another account has one too.
