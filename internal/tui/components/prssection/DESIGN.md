# Integrated PR Notifications & Reviewed PR Hiding — Design & Handoff Guide

## 1. Overview & Goals

By default, `gh-dash` separates GitHub inbox activity into a dedicated `Notifications` view. This patch integrates notification and review-queue workflows directly into the **PRs** view:

1. **Authored PRs (`author == ctx.User`, e.g., "My Pull Requests")**:
   - **New comments / reviews / review threads**: Shows `+N` badges on PR rows and suppresses comments/reviews authored by the user themselves.
   - **CI status updates**: Alerts immediately when any CI job fails (even while other checks are still `PENDING`), as well as on terminal transitions (`SUCCESS`, `FAILURE`, `ERROR`). Resets cleanly on new commits and re-runs.
   - **Merged PRs**: Alerts when an authored PR becomes `MERGED`, including PRs that disappeared from an `is:open` tab between refreshes (kept visible with a `Merged` badge until acknowledged).
2. **Others' PRs (`author != ctx.User`, e.g., "Needs My Review")**:
   - **Hidden by default once reviewed**: Automatically hides PRs where `latestReviews` shows a review by `ctx.User` on the current head commit (and on `v` approval in `gh-dash`), or manually via **`D`**.
   - **Toggle visibility**: **`H`** temporarily toggles hidden reviewed PRs into/out of view (`[hidden]` badge + pager count). **`D`** hides an active PR or permanently unhides a PR when shown via `H`.
   - **Auto-resurfacing**: Previously hidden PRs automatically switch back to visible (with `new commits` or `re-requested` badges) when new commits/force-pushes land or when a user/team review request arrives. Pressing **`D`** after the new review hides them again against the updated commit/request snapshot.
3. **Optional Notifications View Removal**:
   - Setting `notificationsSections: []` omits `NotificationsView` from the `s` view-switcher cycle, removes its footer button, and falls back `defaults.view: notifications` to `PRsView` (matching commit `8c8a25b` for `issuesSections: []`).

---

## 2. Branch, Test Binary & Promotion Workflow

- **Feature branch**: `feat/pr-integrated-notifications` (cut from `robin-custom` at `055f59d`, base implementation commit `70ed70d`).
- **Local state file**: `~/.local/state/gh-dash/pr-state.json` (shared unless `XDG_STATE_HOME` is overridden).
- **Isolated test binary**:
  - Installed & ad-hoc signed at `~/.local/bin/gh-dash-test` (`v4.27.0-test`).
  - Invoked via `ghd-test()` in `~/.zshrc` (unsets `GH_TOKEN`/`GITHUB_TOKEN` just like `ghd()`).
  - Existing production extension at `~/.local/share/gh/extensions/gh-dash/gh-dash` (`v4.27.0-local.3`) is untouched.

### Rebuilding & Re-signing the Test Binary

After iterating on `feat/pr-integrated-notifications`:

```sh
SHORT_SHA="$(git rev-parse --short HEAD)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
go build -ldflags "-s -w \
  -X github.com/dlvhdr/gh-dash/v4/cmd.Version=v4.27.0-test \
  -X github.com/dlvhdr/gh-dash/v4/cmd.Commit=${SHORT_SHA} \
  -X github.com/dlvhdr/gh-dash/v4/cmd.Date=${BUILD_DATE} \
  -X github.com/dlvhdr/gh-dash/v4/cmd.BuiltBy=local-test" \
  -o /tmp/gh-dash-test .
strings /tmp/gh-dash-test | grep -F "search(type: ISSUE_ADVANCED"
cp /tmp/gh-dash-test ~/.local/bin/gh-dash-test
chmod +x ~/.local/bin/gh-dash-test
codesign --sign - --force ~/.local/bin/gh-dash-test
```

### Promoting to `robin-custom` (When Ready)

Per [AGENTS.md](../../../../AGENTS.md), personal customizations live as clean commits on `robin-custom`:

```sh
git checkout robin-custom
git merge --squash feat/pr-integrated-notifications   # or cherry-pick/rebase clean commits
git commit -m "feat(prs): integrate PR notifications and reviewed PR hiding"
./build-install.sh
```

---

## 3. Architecture & Complete File Map

| File | Responsibility |
|---|---|
| `internal/config/parser.go` | Adds `Notifications *bool` and `HideReviewed *bool` on `PrsSectionConfig` (`NotificationsEnabled()`, `HideReviewedEnabled()`, both default `true`). |
| `internal/data/prapi.go` | Extends `PullRequestData` GraphQL fields; adds `Key()`, `HeadOid()`, `HeadCommittedAt()`, `CommitCount()`, `CIState()`, `FailedChecksCount()`, `LatestCommentAuthor()`, `LatestReviewAuthor()`, `MyLatestReview()`, `HasDirectReviewRequest()`, `LatestReviewRequestEvent()`, and `FetchPullRequestBasic()`. |
| `internal/data/prstatestore.go` | Singleton `PRStateStore` persisting `pr-state.json`; implements My-PR notification reconciliation, vanished-PR tracking, and reviewed-PR hide/resurface state machine. |
| `internal/data/prstatestore_testing.go` | Test helpers `NewPRStateStoreForTesting` and `OverridePRStateStoreForTesting`. |
| `internal/tui/keys/prKeys.go` | Adds `ToggleShowHiddenPrs` (`H`), `ToggleHidePr` (`D`), `MarkPrNotificationRead` (`n`) to `PRKeys`, `PRFullHelp()`, and `rebindPRKeys()`. |
| `internal/tui/components/prrow/data.go` | Adds `Alert data.PRAlert`, `IsHiddenReviewed bool`, `IsSyntheticMerged bool` to `prrow.Data`. |
| `internal/tui/components/prrow/prrow.go` | Renders unread dot in state column (2-line non-compact) or title prefix (compact), plus inline badges (`Merged`, `+N`, `CI ✓`/`✗N`, `new commits`, `re-requested`, `[hidden]`). |
| `internal/tui/components/tasks/pr.go` | Adds `IsApproved *bool` to `UpdatePRMsg` from `ApprovePR`. |
| `internal/tui/components/prssection/prssection.go` | Separates `allPrs` from visible `Prs`; implements `ReconcileState`, vanished-PR async checking (`VanishedPRsCheckedMsg`), `ToggleShowHiddenPrs`, `ToggleHideCurrentPR`, `AcknowledgeCurrentPR`, `GetNotificationCount`, auto-pagination, and pager hidden counts. |
| `internal/tui/components/tabs/tabs.go` | Defines `NotificationCountProvider` and renders `<count>` badges on tabs with unread PR alerts. |
| `internal/tui/components/footer/footer.go` | Omits `NotificationsView` button and leading separator when `len(ctx.Config.NotificationsSections) == 0`. |
| `internal/tui/ui.go` | Handles `NotificationsView` fallback & view-cycle skipping; reconciles `m.prs` on `userFetchedMsg`; routes `VanishedPRsCheckedMsg`; dispatches `H`/`D`/`n` and active-engagement acknowledgment (`o`, `[`/`]`, `c`). |
| Tests | `internal/data/prapi_test.go`, `internal/data/prstatestore_test.go`, `internal/tui/components/prrow/prrow_test.go`, `internal/tui/components/prssection/prssection_test.go`, `internal/tui/components/prview/reviewers_test.go`, `internal/tui/keys/keys_test.go`, `internal/tui/ui_test.go`. |

---

## 4. GraphQL Query Extensions & Local State Schema

### Extended `PullRequestData` Fields (`internal/data/prapi.go`)

All additions keep the `search(type: ISSUE_ADVANCED, ...)` query lightweight using `last: 1` or bounded `20` nodes:

- **`Commits` (`commits(last: 1)`)**: `TotalCount`, `Commit.Oid`, `Commit.CommittedDate`, `StatusCheckRollup.State`, and `StatusCheckRollup.Contexts` (`contexts(last: 1)` -> `CheckRunCountsByState`, `StatusContextCountsByState`).
- **`Comments` (`comments(last: 1)`)**: `TotalCount` + `Nodes` (`Author.Login`, `UpdatedAt`).
- **`Reviews` (`reviews(last: 1)`)**: `TotalCount` + `Nodes` (`Author.Login`, `State`, `UpdatedAt`).
- **`LatestReviews` (`latestReviews(last: 20)`)**: `Author.Login`, `State`, `SubmittedAt`, `UpdatedAt`, `Commit.Oid`.
- **`ReviewRequests` (`reviewRequests(first: 20)`)**: `TotalCount` + `Nodes` (`User.Login`, `Team.Slug`, etc.).
- **`ReviewRequestEvents` (`timelineItems(last: 1, itemTypes: [REVIEW_REQUESTED_EVENT])`)**: `TotalCount` + `CreatedAt` + `RequestedReviewer` (`User` / `Team`).
- **`FetchPullRequestBasic(prUrl)`**: Lightweight `resource(url: $url)` query returning `PullRequestData` (used only for recently vanished authored PRs, capped at 5 per page-1 refresh).

### Local Persistence (`~/.local/state/gh-dash/pr-state.json`)

```json
{
  "myPrs": {
    "owner/repo#123": {
      "key": "owner/repo#123",
      "url": "https://github.com/owner/repo/pull/123",
      "repo": "owner/repo",
      "number": 123,
      "seenState": "OPEN",
      "seenCommentCount": 2,
      "seenReviewCount": 1,
      "seenReviewThreadCount": 0,
      "seenCiState": "SUCCESS",
      "seenFailedChecks": 0,
      "seenHeadOid": "abc123",
      "seenAt": "2026-12-05T10:00:00Z",
      "unreadCommentsDelta": 0,
      "unreadCiState": "",
      "unreadFailedChecks": 0,
      "unreadMerged": false,
      "mergedPr": null,
      "filterKeys": [],
      "updatedAt": "2026-12-05T10:00:00Z"
    }
  },
  "reviews": {
    "owner/repo#456": {
      "mode": "hidden",
      "headOid": "def456",
      "commitCount": 3,
      "directReviewRequested": false,
      "latestReviewRequestAt": "2026-12-05T09:50:00Z",
      "hiddenAt": "2026-12-05T10:05:00Z",
      "resurfacedReason": "",
      "resurfacedAt": "0001-01-01T00:00:00Z",
      "updatedAt": "2026-12-05T10:05:00Z"
    }
  },
  "filterOpen": {
    "is:open author:@me": [
      { "key": "owner/repo#123", "url": "https://github.com/owner/repo/pull/123", "number": 123 }
    ]
  }
}
```

- Writes are atomic (`os.CreateTemp` + `os.Rename`), serialized with `saveMu` and tracked by `saveWg` so `Flush()` waits for all background writes before returning.
- `pruneLocked()` deletes `myPrs` and `reviews` entries whose `UpdatedAt` is zero or older than 90 days on load.

---

## 5. State Machines & Key Invariants

### Authored PRs (`ReconcileMyPR`)

- **Cold start**: First time a PR is seen, `Seen*` baselines are seeded silently (`PRAlert{}`).
- **Comments**: Increases in `Comments.TotalCount`, `Reviews.TotalCount`, or `ReviewThreads.TotalCount` set `UnreadCommentsDelta`. If only a single counter grew and the latest author (`LatestCommentAuthor()` / `LatestReviewAuthor()`) matches `currentUser`, the baseline advances silently. `BumpSelfComment` handles comments posted directly from `gh-dash`.
- **Multi-job CI alerts**:
  - `FailedChecksCount()` sums failing counts across both `CheckRunCountsByState` (`checks.IsConclusionAFailure`) **and** `StatusContextCountsByState` (`checks.IsConclusionAFailure || state == "ERROR"` — `ghchecks.IsConclusionAFailure` does not treat `"ERROR"` as a `CheckRunState` failure).
  - If `HeadOid` changes (new commit pushed), `SeenHeadOid`, `SeenCIState`, `SeenFailedChecks`, and unread CI alerts reset without alerting on `PENDING`/`EXPECTED`.
  - Any increase in `currFailed` (`currFailed > SeenFailedChecks && currFailed > UnreadFailedChecks`) alerts `"FAILURE"` immediately with `FailedChecks = currFailed`, even while overall `CIState()` is still `PENDING`/`EXPECTED`.
  - Terminal `CIState()` (`SUCCESS`, `FAILURE`, `ERROR`) different from `SeenCIState` sets `UnreadCIState`.
  - When a re-run starts on the same commit (`isPendingCIState(currCI)` while `isTerminalCIState(SeenCIState) || currFailed < SeenFailedChecks`), `SeenCIState` and `SeenFailedChecks` are lowered so completion or another failure alerts again.
- **Merges**:
  - In-list `OPEN -> MERGED` sets `UnreadMerged = true` and snapshots `MergedPR`.
  - On fresh page-1 fetches (`checkVanished == true`), `DiffAndUpdateFilterOpen(filterKey, openAuthored)` finds up to 5 previously open authored PRs missing from the current filter (keyed by effective `m.GetFilters()` so `/` or `t` filtering doesn't cause false positives). `VanishedPRsCheckedMsg` records `MERGED` PRs via `RecordVanishedMergedPR` (injected at the top of the tab with `IsSyntheticMerged: true`) and ignores `CLOSED` PRs via `MarkVanishedClosedPR`. `MarkSelfMerged` suppresses alerts when merged via `gh-dash`'s `m` action.
- **Clearing (`AcknowledgeCurrentPR(removeSynthetic bool)`)**:
  - `n` calls `AcknowledgeCurrentPR(true)` — resets baselines, clears alerts, and immediately removes `IsSyntheticMerged` rows from view.
  - Active engagement (`o`, `[`/`]`, `c` in `ui.go`) calls `AcknowledgeCurrentPR(false)` — resets baselines and clears alerts in-place while keeping `IsSyntheticMerged` rows on screen until `n` or next refresh so cursor doesn't jump mid-inspection.
  - Simple `j`/`k` cursor movement never clears alerts.

### Others' PRs (`ReconcileOtherPR`)

- `Mode == "shown"` always stays visible (set by pressing `D` on a `[hidden]` PR while `H` is enabled).
- `Mode == "hidden"` hides the PR by default (`IsHiddenReviewed = true`), unless:
  1. **New commits**: `currOid != st.HeadOid` (catches pushes/rebases/force-pushes) or `currCommitCount > st.CommitCount` → clears `Mode`, sets `ResurfacedReason = "new_commits"` and `ResurfacedAt`.
  2. **New review request**:
     - `HasDirectReviewRequest(currentUser)` flips `false -> true`, **or**
     - `LatestReviewRequestEvent` has `CreatedAt` newer than both `st.LatestReviewRequestAt` and `st.HiddenAt` for `currentUser` (or a team in a `review-requested:` section).
     - Clears `Mode`, sets `ResurfacedReason = "review_requested"` and `ResurfacedAt`.
     - If `DirectReviewRequested` was `true` when `D` was pressed and later drops to `false`, it is silently cleared so a future re-request triggers.
- **Automatic hiding (`Mode == ""`)**:
  - If `MyLatestReview(currentUser)` exists (non-`PENDING`), `!HasDirectReviewRequest(currentUser)`, and the reviewed commit matches current `HeadOid` (or `HeadCommittedAt <= review.UpdatedAt`), auto-hides (`Mode = "hidden"`).
  - **Resurface guard**: Uses `!st.ResurfacedAt.IsZero() && !myRev.UpdatedAt.After(st.ResurfacedAt)` (instead of checking `ResurfacedReason != ""`) so dismissing the resurface badge with `n` (`ClearResurfacedReason`) does **not** immediately re-hide the PR using an older review before a new review is submitted or `D` is pressed.
- Pressing **`v`** (`ApprovePR` -> `UpdatePRMsg{IsApproved: true}`) automatically calls `HideReviewedPR` and reconciles immediately.

### UI & Concurrency Invariants (Pitfalls Avoided)

1. **`allPrs` vs visible `Prs`**: `m.allPrs` holds all fetched + synthetic PRs; `m.Prs` holds **only visible PRs**. Never index `m.allPrs` with table/cursor indices — keeping `m.Prs` as visible items keeps `GetCurrRow()`, `NumRows()`, `Table.Rows`, and `prfuzzy` (`opt+/`) aligned without index translation bugs.
2. **Stacked PR detection across hidden PRs**: `BuildRows()` builds `openHeadRefs` from `m.allPrs` (falling back to `m.Prs` if empty) so stacked PRs retain `StackIcon` even when their base PR is reviewed & hidden.
3. **Startup `ctx.User` vs section fetch race**: `fetchUser` and `fetchAllViewSections()` run concurrently at startup. If `SectionPullRequestsFetchedMsg` arrives first, `ReconcileState` defers reconciliation because `m.Ctx.User == ""`. When `userFetchedMsg` arrives in `ui.go`, it reconciles PR sections **only where `prSection.PageInfo != nil`** — otherwise an un-fetched section (`allPrs == nil`) would wipe `FilterOpen` and treat all prior open PRs as vanished.
4. **Preserve returned commands on active section**: `ui.go` `updateSection()` uses `cmd = tea.Batch(cmd, m.onViewedRowChanged())` rather than overwriting `cmd`, so `VanishedPRsCheckedMsg` and auto-pagination commands from active PR tabs aren't dropped.
5. **No I/O in `BuildRows()`**: `prssection.Update` calls `m.Table.SetRows(m.BuildRows())` on every message/tick; all disk I/O and state reconciliation stays in `ReconcileState()`, `applyUpdatePRMsg()`, `ToggleHideCurrentPR()`, and `AcknowledgeCurrentPR()`.
6. **ANSI reset safety**: Multi-line cells in `prrow.go` and `tabs.go` use `utils.GetStylePrefix` and `utils.RemoveLastReset` so selected-row and active-tab background colors extend cleanly to cell edges.

---

## 6. Keybindings & Configuration Reference

### Built-in PR Keybindings (`internal/tui/keys/prKeys.go`)

| Default Key | Config `builtin` Name | Action |
|---|---|---|
| `H` | `toggleShowHiddenPrs` | Toggle showing/hiding reviewed PRs in current tab |
| `D` | `toggleHidePr` | Hide selected PR as reviewed, or unhide it when visible via `H` |
| `n` | `markPrNotificationRead` | Mark selected PR notification read (and dismiss synthetic merged PRs) |

*(Note: A "mark all in tab read" keybinding such as `N` was intentionally omitted.)*

### YAML Configuration (`config.yml`)

Zero config changes are required; defaults enable both features for all PR sections. Optional per-section overrides:

```yaml
notificationsSections: [] # Optional: hides standalone Notifications view & footer button

prSections:
  - title: My Pull Requests
    filters: is:open author:@me
    notifications: true   # default true
    hideReviewed: false   # optional override (only affects non-authored PRs anyway)
  - title: Needs My Review
    filters: is:open review-requested:@me
    hideReviewed: true    # default true
```

---

## 7. Verification & Testing Guide

Run the full uncached test suite inside sandbox using temporary XDG paths (otherwise `internal/tui` tests attempt to read `~/.config/gh-dash/config.yml`):

```sh
XDG_CONFIG_HOME=/tmp/gh-dash-test-cfg XDG_STATE_HOME=/tmp/gh-dash-test-state go test -count=1 ./...
```

Testing conventions in this feature:
- Always isolate state in tests with `data.NewPRStateStoreForTesting(...)` + `data.OverridePRStateStoreForTesting(store)` and `t.Cleanup(func() { _ = store.Flush() })` so background saves finish before `t.TempDir()` cleanup and real `~/.local/state/gh-dash/pr-state.json` is never touched.
- In GraphQL mock JSON for `shurcooL-graphql` tests, omit `"__typename"` unless the query struct explicitly requests a `Typename` field; otherwise `shurcooL-graphql` rejects unmarshaling.

---

## 8. Natural Next Steps / Future Ideas

- **Live usage validation**: Test `ghd-test` against real GitHub PRs (comments, partial CI failures, merged PRs vanishing from `is:open`, `D`/`H`/resurface flow) and adjust alert clearing rules, badge formatting, or colors if desired.
- **Potential enhancements**:
  - Optional pinning/sorting of unread or resurfaced PRs to the top of a tab.
  - Optional desktop notifications via `github.com/gen2brain/beeep` (already a dependency in `watchChecks.go`).
  - Re-request detection when user is removed & re-added via team without direct user mention outside `review-requested:` sections.
- **Promotion**: Once satisfied with `ghd-test`, merge/squash onto `robin-custom` and run `./build-install.sh` per [AGENTS.md](../../../../AGENTS.md).
