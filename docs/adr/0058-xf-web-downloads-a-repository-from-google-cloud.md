---
status: accepted
---

# xf web downloads a Dataform repository from Google Cloud

People who have only used Dataform in the Google Cloud console have no project on their computer, and xf web's first page asked them for the path of one.
It now offers *From Google Cloud* beside *From a folder*: the setup steps that are left, the project's Dataform repositories, and a download with `git clone`, after which the project opens and asks where prod is.
No command has to be typed.

- **Git downloads it, in the background, and can't ask for anything.**
  The page shows the progress and has a *Cancel* button, a refusal can be explained, and it works on Windows, where there is no terminal tab.
  Git's prompt, its askpass programs and ssh's questions are off, and it has no terminal, so it fails rather than wait on a question nobody sees.
  Signing in is a step of its own: xf names the host, and the command for it runs in the terminal tab, where its questions show, then *Try again*.
- **Only the sign-in this computer already has is used.**
  xf doesn't ask for a password or a token, and doesn't send Git the tokens saved in its settings, which are for reading pull requests.
  The repository is downloaded over the protocol of its address; the other one is tried only when its button is pressed.
  An unknown SSH host is never accepted for the user: its step shows the fingerprint to compare.
  The user's own `core.sshCommand` and credential helper are used, never those of a repository xf happens to run in.
- **A failure asks for a sign-in only when the host did.**
  Git ends nearly every failure over SSH with the same words, so xf goes by what the host, ssh or curl said before them: a host that wasn't reached, or an ssh that didn't start, is called that.
  What it doesn't recognize is shown as Git said it.
- **The address of a repository is not trusted.**
  Somebody else typed it in the console, and some of Git's addresses run programs.
  `internal/gitclone` takes only `https://`, `ssh://` and `user@host:path`, refuses `http://`, `ext::`, `file:`, paths and anything that could read as an option, and limits Git to those two protocols, redirects included.
  A user name or password in an `https://` address is dropped, so it is never shown, saved in the clone or logged.
  The page names a repository of the list the server fetched, never an address.
- **It makes a new folder, and deletes only that.**
  The folder is shown first and can be changed (`~/repos/<name>` unless changed), and a name that is taken, even by an empty folder, gets a free one suggested.
  The folder is always made by xf, which fails if anything has its name by then, so Git never writes in another's.
  A download that fails or is cancelled removes the folder it made, after checking it is still that one; if that can't be told, the folder stays and the page says so.
- **The whole history is downloaded.**
  The branch checks compare with an older commit, and a shallow clone has none.
- **The files are written once, for one branch.**
  Git clones without them, then checks out the branch Dataform reads the repository from, or the remote's own when that one is gone, which the page then says.
  Cloning one branch and switching to the other could stop halfway and leave a mix of both; now that step counts as part of the download, and one that fails or is cancelled there is removed too.
- **One download runs at a time, and it belongs to xf web, not to the tab.**
  It goes on when the tab closes, any other tab shows it, and quitting xf web cancels it and cleans up.
- **Google Cloud is asked only when the button is pressed.**
  gcloud's current project and the sign-in's quota project are suggested once the setup steps are done, as a first sign-in sets them, each saying where it came from, and any other can be typed.
  Listing the user's projects would need another permission, so xf doesn't.
  A copy already on the computer is found among the projects xf knows, by its Git remote, and offered instead of a second one; the disk isn't searched.
- **The setup list is the one a project has, cut to what comes first.**
  Git, the Google Cloud CLI and the Google sign-in are needed to list and download; Node.js and the Dataform CLI wait for the project's page.
  Its terminal starts in the home folder, and the rule of one step at a time covers it too.
- **Only a browser on this computer can do it.**
  With `--allow-host`, other devices get a 403, and the page says to use this computer.
  They can already type in an open project's terminal, so this is no wall against somebody with the token; but downloading another repository onto somebody's computer is not what they were let in for.
- **The prod question comes once, after the first compile without errors.**
  xf web remembers, until it quits, which repository a folder was downloaded from, so the form suggests the release configurations of that one rather than of one with the same name.

## Considered options

- **Cloning in the terminal tab**, where Git could ask its questions.
  There is no such tab on Windows, and xf could neither tell a refusal from a typing mistake nor say what to do next.
- **Reading the files through the Dataform API**, which needs no Git sign-in.
  They would come without history or branches, and with no way to commit.
- **Cloning with the tokens in xf's settings.**
  They may be read-only, GitLab's and GitHub's differ, and `git push` would then fail after a download that worked.

## Consequences

- A repository without a Git remote can't be opened: the page says so and links to it in the console.
  The same goes for one connected through a link that has no address in the API.
- The fields of a connected repository (`gitRemoteSettings`) are read as the API reference has them, each on its own, so one that is missing or changed loses only itself.
