# Issue tracker: GitHub

Issues and specs are GitHub issues on `ashish10alex/xf`, worked with `gh` (`gh issue view <n> --comments` to fetch a ticket; "publish to the issue tracker" means `gh issue create`).
PRs are not a request surface: `/triage` leaves them out.
A bare `#42` may be an issue or a PR (one number space): try `gh pr view 42`, then `gh issue view 42`.

## Wayfinding operations

Used by `/wayfinder`. The **map** is one issue labelled `wayfinder:map` (Notes / Decisions-so-far / Fog); its **child** issues are the tickets.

- **Child ticket**: a GitHub sub-issue of the map (`gh api` on the sub-issues endpoint), labelled `wayfinder:<type>` (`research`/`prototype`/`grilling`/`task`).
  Without sub-issues, list it in a task list in the map body and start its body with `Part of #<map>`.
- **Blocking**: GitHub's native issue dependencies: `gh api --method POST repos/<owner>/<repo>/issues/<child>/dependencies/blocked_by -F issue_id=<blocker-db-id>`, where `<blocker-db-id>` is the blocker's database id (`gh api repos/<owner>/<repo>/issues/<n> --jq .id`, not the `#number` or `node_id`).
  `issue_dependencies_summary.blocked_by` counts open blockers. Without dependencies, a `Blocked by: #<n>, #<n>` line at the top of the body.
- **Frontier**: the map's open children with no open blocker and no assignee; first in map order wins.
- **Claim**: `gh issue edit <n> --add-assignee @me`, the session's first write.
- **Resolve**: `gh issue comment <n> --body "<answer>"`, `gh issue close <n>`, then add a pointer (gist + link) to the map's Decisions-so-far.
