# Releasing xf

A release is a `v*` tag on `main`: `.github/workflows/release.yml` runs GoReleaser (`.goreleaser.yaml` lists what it publishes: the GitHub Release, the Homebrew tap, the Scoop bucket, a winget pull request).

## Tagging a release

1. **Check `main`.**
   Run `just check` and `just release-preflight` (checks `.goreleaser.yaml`, builds a clean detached snapshot of `HEAD`, checks Windows CI on `HEAD`, and prints `XF_SKIP_WINGET`).
   Done when `just check` and `just release-preflight` pass and the Windows workflow is green on `main`'s last commit that changed xf (it skips pushes of docs, site and benchmark files alone; `just release-preflight` prints the run that counts).
2. **Tag it.**
   Ask the user for the version, then `git tag -a vX.Y.Z -m vX.Y.Z` on `main` and push the tag.
   The workflow takes 3 to 6 minutes: wait for it with `gh run watch <id> --exit-status` as a background command, never in the foreground, where it holds the session until it ends.
   Done when the release workflow is green, the GitHub Release has every archive and `checksums.txt`, the tap and the bucket have a commit for the version, and the winget pull request is open (unless winget is skipped, below).
3. **Move the site to it.**
   The CI snippets in `site/index.html` name a release, for the GitHub Action, the GitLab template and the download (`grep -n 'v0\.' site/index.html`).
   Done when they name the new tag, shipped as `docs(site): …`.

## While a winget pull request is pending

Each release opens a pull request on `microsoft/winget-pkgs`, which waits for a volunteer moderator, a new package longest.
A release while one is open would queue a second beside it.
So while one is open, set the repository variable `XF_SKIP_WINGET` to `1` (`gh variable set XF_SKIP_WINGET --body 1`): the release workflow passes it to GoReleaser, which then leaves winget out and publishes the rest.
Once the pull request merges, delete it (`gh variable delete XF_SKIP_WINGET`), and the next release goes to winget again.
Winget users skip the versions released in between.

## When a release fails

- **Pushing to the tap, the bucket or the fork fails**: the `XF_PACKAGES_TOKEN` secret, a classic token with the `public_repo` scope (a fine-grained one can't open the pull request on `microsoft/winget-pkgs`), has expired.
  The user makes a new one and saves it; never handle the token.
- **Defender or SmartScreen flags `xf.exe`**: the Windows builds are unsigned.
  Run the release's zip on a Windows machine with real-time protection on, `xf serve --dir <project>` included (the engine copies itself into `%LocalAppData%\xf\bin`), and submit a flagged file to Microsoft as a false positive.
- **macOS refuses to open xf**: the Mac builds aren't notarized; the cask's postflight removes the quarantine attribute, and `install.sh` downloads with `curl`, which sets none.
