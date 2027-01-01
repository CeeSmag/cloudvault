# Releasing CloudVault

A release is a finished CloudVault that people can fetch. GitHub builds it, for ordinary computers and for small
ones such as the Raspberry Pi (with a 64-bit system). It does so only when you start it, and it waits for your click
before anything is published.

Each release is signed with a key that only you have. CloudVault knows the public half of that key and takes a new
version only when the signature is right. The other half, the private one, is what this page is about: whoever has it
can sign in your name.

You need `openssl` and `gh`, the program of GitHub for the terminal (`sudo pacman -S --needed openssl github-cli`, or
`sudo apt install openssl gh`), and are logged in with `gh auth login`.

## Once: the keys

You make two. One is for GitHub, the other is a spare that lies in a drawer. CloudVault knows both from the first
release on, so that you can change to the spare at any time.

1. **Make them.** In a terminal, in the folder of CloudVault:

       scripts/release.sh key ~/cloudvault-release.key
       scripts/release.sh key ~/cloudvault-spare.key

   The two private halves are now in those files, which only you can read. The two public halves are in the code, in
   `internal/release/keys.pem`; they may be seen by everybody. Commit and push that file.

2. **Make the place on GitHub.** Open the repository in the browser: **Settings**, **Environments**, **New environment**.
   Name it `release`, exactly so. Then, on the page that opens:
   - tick **Required reviewers**, enter your own name, and leave "Prevent self-review" unticked;
   - under **Deployment branches and tags** choose **Selected branches and tags** and add `main`;
   - press **Save protection rules**.

3. **Put the first key there.** In a terminal:

       gh secret set RELEASE_KEY --repo CeeSmag/cloudvault --env release < ~/cloudvault-release.key

   It is not shown, and GitHub never shows it again either, not even to you. Do not add it under "Secrets and
   variables" of the whole repository: there it would be used without your click.

4. **Keep both files somewhere safe,** and not only on this computer: in a password manager, or on two USB sticks. When
   you have looked that the copies can be read, delete the two files from this computer.

Never send a key to anybody, by mail or in a chat, and paste it nowhere else. Nobody who helps you needs it.

## Each time: a release

1. Everything that is to go in is on `main` on GitHub, and its checks are green (**Actions**, **CI**).
2. **Actions**, **Release**, **Run workflow**. Write what is new, in words that everybody understands, and put a `;`
   between two points. People read this before they update, on the page of the release and in the question that the
   dashboard asks, so it has to fit in both places (not "this page"). Press **Run workflow**.
3. GitHub builds both programs and tries them out. Then it waits, and the page says **Review deployments**. Before you
   press it, look at the list on the same page: is it the version you want, and what is new in it? Look also at what was
   changed since the last release (**Code**, **Commits**), and whether all of it is yours.
4. **Review deployments**, tick `release`, **Approve and deploy**. A moment later the version is on the page **Releases**.

If a step turns red, nothing was published. Its text says why.

Within a day every CloudVault that runs tells its owner. It installs nothing before they say yes, and goes back to the
version before when the new one does not start on their computer. So a new version must not write the settings, or
anything else, in a way that the version before does not understand. Where that is needed, first make a release that
understands both, and with the next one write the new way.

The system gives a start 30 seconds, and ends it then. A new version that needs longer for its first one, to convert
something say, is taken for one that does not work. Let it answer first, and do such work while it runs.

Every CloudVault that was ever installed has to understand `release.txt`. So `news` stays a list of plain texts, and
what is there keeps its form. Something new gets a name of its own at the top: older versions pass over it.

## Taking one back

**Releases**, the version, the pencil (**Edit**), tick **Set as a pre-release**, **Update release**. From then on
everybody is offered the version before it.

Who has the bad version already keeps it, because CloudVault never goes back to an older one. So put the fault right and
make a new release soon.

## When a key is lost or stolen

- **You have lost your copy, but GitHub still has the key.** Releases go on as before. Change to the spare all the same,
  without haste, as below.
- **Somebody else may have the key.** With the key alone they can do nothing yet: they also need your GitHub account to put
  something on the release page. Change to the spare on the same day.
- **Both keys are gone.** Nobody loses files, and every CloudVault goes on working. But none of them takes a new version
  any more: make two new keys, make a release, and tell people to fetch CloudVault once by hand, as in the README.

**Changing to the spare:**

1. `gh secret set RELEASE_KEY --repo CeeSmag/cloudvault --env release < cloudvault-spare.key`
2. Make a new spare with `scripts/release.sh key`, under a new name.
3. Take the old key out of `internal/release/keys.pem`: it is the first of the three blocks there. Commit and push.
4. Make a release. Whoever installs it no longer trusts the old key.

A CloudVault that has missed two such changes, because nobody has updated it for long, knows neither of the two keys of
now. It says that the new version cannot be trusted, and goes on working as it is. Its owner can fetch CloudVault once by
hand, as in the README. Or a release is signed with an older key as well: there may be several signatures on the first line
of `release.txt`, with spaces between them, and one that a CloudVault knows is enough for it. `scripts/release.sh` writes
only one until somebody needs more. So keep an old key that nobody has stolen, and change a key only when you have to.

## What the signature does not protect against

It does not protect the very first download: whoever fetches CloudVault by hand has only the https of GitHub, and can
compare the fingerprint as in the README. CloudVault checks the signature from the first update on.

It says that GitHub built this program from `main` and that you clicked. It does not say that the program is good:
whoever gets a change into `main`, or into one of the libraries that CloudVault is built with, has it in the next release
that you approve, and a change to the workflow itself could even give the key away once you have clicked. So look at what
was changed before you click, let nobody else write to `main`, and protect your GitHub account with a second factor.
