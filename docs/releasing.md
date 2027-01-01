# Releasing CloudVault

A release is a CloudVault binary that people can download. GitHub Actions builds it for two architectures: `amd64` (PCs
and servers with an Intel or AMD CPU) and `arm64` (ARM hosts such as a Raspberry Pi with a 64-bit system). The workflow
runs only when you start it, and waits for your approval before anything is published.

Each release is signed with an Ed25519 private key that only you have. CloudVault contains the matching public key and
installs an update only if the signature is valid. This page is about the private key: whoever has it can sign releases
in your name.

You need `openssl` and `gh`, the command-line client of GitHub (`sudo pacman -S --needed openssl github-cli`, or
`sudo apt install openssl gh`), and are logged in with `gh auth login`.

## Once: the keys

You create two key pairs: one for GitHub, and a spare that is stored offline. CloudVault trusts both from the first
release on, so you can switch to the spare at any time.

1. **Create the keys.** In a terminal, in the directory of the CloudVault repository:

       scripts/release.sh key ~/cloudvault-release.key
       scripts/release.sh key ~/cloudvault-spare.key

   These files contain the two private keys, readable only by your user. The two public keys are in the repository, in
   `internal/release/keys.pem`; they are not secret. Commit and push that file.

2. **Create the environment on GitHub.** Open the repository in the browser: **Settings**, **Environments**, **New
   environment**. Name it exactly `release`. Then, on the page that opens:
   - tick **Required reviewers**, enter your own name, and leave "Prevent self-review" unticked;
   - under **Deployment branches and tags** choose **Selected branches and tags** and add `main`;
   - press **Save protection rules**.

3. **Store the first key as a secret of that environment.** In a terminal:

       gh secret set RELEASE_KEY --repo CeeSmag/cloudvault --env release < ~/cloudvault-release.key

   GitHub never shows the value again, not even to you. Do not add it under "Secrets and variables" of the whole
   repository: workflows could then use it without your approval.

4. **Back up both key files** outside of this host: in a password manager, or on two USB drives. After you have verified
   that the copies are readable, delete the two files from this host.

Never send a private key to anybody, by email or in a chat, and do not paste it anywhere else. No support request needs it.

## Each time: a release

1. All commits for the release are on `main` on GitHub, and its checks are green (**Actions**, **CI**).
2. **Actions**, **Release**, **Run workflow**. Enter the release notes: short, in technical terms, understandable without
   the source code, with a `;` between two entries. Users read them before they update, on the release page and in the
   confirmation of the dashboard, so they have to fit in both places (not "this page"). Press **Run workflow**.
3. GitHub builds both binaries and runs the smoke test on each. Then it waits, and the page shows **Review deployments**.
   Before you press it, check the release manifest on the same page: is it the right version, with the right release
   notes? Also check the commits since the last release (**Code**, **Commits**), and that all of them are yours.
4. **Review deployments**, tick `release`, **Approve and deploy**. A moment later the version is on the page **Releases**.

If a step turns red, nothing was published. The log of the step shows the error.

Every running CloudVault with an active update check reports the update within 24 hours. It installs it only after
confirmation, and rolls back to the previous version if the new one fails the health check on that host. So a new
version must not write the configuration, or any other file, in a format that the previous version cannot read. Where
that is needed, first publish a release that reads both formats, and write the new format with the next one.

systemd allows 30 seconds for a start (`TimeoutStartSec`) and then stops the service. A new version that needs longer
for its first start, for example to convert data, fails the health check. Respond to requests first, and do such work in
the background.

Every CloudVault version ever installed has to parse `release.txt`. So `news` stays a list of plain strings, and the
existing fields keep their format. New data goes into a new top-level field: older versions ignore it.

## Withdrawing a release

**Releases**, the version, the pencil (**Edit**), tick **Set as a pre-release**, **Update release**. From then on the
previous version is offered as the latest release.

Hosts that already run the withdrawn version keep it, because CloudVault never installs an older version. So fix the
error and publish a new release soon.

## When a key is lost or stolen

- **Your copy is lost, but GitHub still has the key.** Releases keep working. Switch to the spare anyway, as below; it is
  not urgent.
- **Somebody else may have the key.** The key alone is not enough: to publish something on the release page they also need
  your GitHub account. Switch to the spare on the same day.
- **Both keys are lost.** No files are lost, and every installed CloudVault keeps running, but none of them accepts an
  update any more: create two new keys, publish a release, and tell users to download CloudVault once manually, as in the
  README.

**Switching to the spare:**

1. `gh secret set RELEASE_KEY --repo CeeSmag/cloudvault --env release < cloudvault-spare.key`
2. Create a new spare with `scripts/release.sh key`, under a new file name.
3. Remove the old key from `internal/release/keys.pem`: it is the first of the three blocks there. Commit and push.
4. Publish a release. Versions from this one on no longer trust the old key.

An installation that missed two such changes, because it was not updated for a long time, trusts neither of the two
current keys. It reports "release signature verification failed" and keeps running its installed version. Its owner can
download CloudVault once manually, as in the README. Alternatively, a release can also be signed with an older key: the
first line of `release.txt` may hold several signatures, separated by spaces, and one trusted signature is enough.
`scripts/release.sh` writes only one until more are needed. So keep old keys that were not stolen, and change a key only
when necessary.

## What the signature does not protect against

It does not protect the first, manual download: that one is protected only by the HTTPS connection to GitHub, and can be
verified with the SHA-256 checksum as in the README. CloudVault verifies the signature from the first update on.

It proves that GitHub built this binary from `main` and that you approved it. It does not prove that the code is safe:
whoever gets a change into `main`, or into one of the dependencies of CloudVault, has it in the next release that you
approve, and a change to the workflow itself could even leak the key after your approval. So review the changes before
you approve, give nobody else write access to `main`, and protect your GitHub account with two-factor authentication.
