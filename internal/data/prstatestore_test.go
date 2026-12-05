package data

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	graphql "github.com/cli/shurcooL-graphql"
	checks "github.com/dlvhdr/x/gh-checks"
	"github.com/stretchr/testify/require"
)

func makeTestPR(repo string, num int, author, state, headOid, ciState string, failedRuns int) PullRequestData {
	pr := PullRequestData{
		Number: num,
		Title:  "Test PR",
		State:  state,
		Url:    "https://github.com/" + repo + "/pull/1",
	}
	pr.Author.Login = author
	pr.Repository.NameWithOwner = repo
	var counts []ContextCountByState
	if failedRuns > 0 {
		counts = append(counts, ContextCountByState{
			Count: graphql.Int(failedRuns),
			State: checks.CheckRunStateFailure,
		})
	}
	pr.Commits = LastCommitStatus{
		TotalCount: 1,
		Nodes: []LastCommitStatusNode{
			{
				Commit: LastCommitStatusCommit{
					Oid: graphql.String(headOid),
					StatusCheckRollup: LastCommitRollup{
						State: graphql.String(ciState),
						Contexts: LastCommitRollupContexts{
							CheckRunCountsByState: counts,
						},
					},
				},
			},
		},
	}
	return pr
}

func TestPRStateStore_MyPRsNotifications(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pr-state.json")
	store := NewPRStateStoreForTesting(path)
	t.Cleanup(func() { _ = store.Flush() })

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store.nowFn = func() time.Time { return now }

	// Cold start seeds baseline without alerting.
	pr := makeTestPR("owner/repo", 10, "robin", "OPEN", "sha1", "PENDING", 0)
	pr.Comments.TotalCount = 1
	alert := store.ReconcileMyPR(pr, "robin")
	require.False(t, alert.HasAlert())

	// Self-comment increments baseline silently without alert.
	pr.Comments.TotalCount = 2
	pr.Comments.Nodes = []CommentAuthorNode{{Author: struct{ Login string }{Login: "robin"}}}
	alert = store.ReconcileMyPR(pr, "robin")
	require.False(t, alert.HasAlert())

	// Comment from someone else triggers NewComments alert.
	pr.Comments.TotalCount = 4
	pr.Comments.Nodes = []CommentAuthorNode{{Author: struct{ Login string }{Login: "alice"}}}
	alert = store.ReconcileMyPR(pr, "robin")
	require.True(t, alert.HasAlert())
	require.Equal(t, 2, alert.NewComments)

	// Acknowledge clears alert.
	store.AcknowledgeMyPR(pr)
	alert = store.ReconcileMyPR(pr, "robin")
	require.False(t, alert.HasAlert())

	// Multi-job early failure while overall CI is still PENDING triggers FAILURE alert immediately.
	pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.CheckRunCountsByState = []ContextCountByState{
		{Count: 1, State: checks.CheckRunStateFailure},
	}
	alert = store.ReconcileMyPR(pr, "robin")
	require.Equal(t, "FAILURE", alert.CIState)
	require.Equal(t, 1, alert.FailedChecks)

	// Second failing job updates failed count.
	pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.CheckRunCountsByState = []ContextCountByState{
		{Count: 2, State: checks.CheckRunStateFailure},
	}
	alert = store.ReconcileMyPR(pr, "robin")
	require.Equal(t, "FAILURE", alert.CIState)
	require.Equal(t, 2, alert.FailedChecks)

	// Acknowledge early failures, then verify terminal FAILURE still transitions cleanly or re-run resets.
	store.AcknowledgeMyPR(pr)
	// New commit pushed: resets CI alert & skips PENDING noise, then SUCCESS triggers alert.
	pr = makeTestPR("owner/repo", 10, "robin", "OPEN", "sha2", "PENDING", 0)
	pr.Comments.TotalCount = 4
	alert = store.ReconcileMyPR(pr, "robin")
	require.False(t, alert.HasAlert())

	pr = makeTestPR("owner/repo", 10, "robin", "OPEN", "sha2", "SUCCESS", 0)
	pr.Comments.TotalCount = 4
	alert = store.ReconcileMyPR(pr, "robin")
	require.Equal(t, "SUCCESS", alert.CIState)
	require.Equal(t, 0, alert.FailedChecks)

	// Acknowledge SUCCESS, then re-run on same sha2 -> PENDING -> FAILURE.
	store.AcknowledgeMyPR(pr)
	pr = makeTestPR("owner/repo", 10, "robin", "OPEN", "sha2", "PENDING", 0)
	pr.Comments.TotalCount = 4
	alert = store.ReconcileMyPR(pr, "robin")
	require.False(t, alert.HasAlert())

	pr = makeTestPR("owner/repo", 10, "robin", "OPEN", "sha2", "ERROR", 1)
	pr.Comments.TotalCount = 4
	alert = store.ReconcileMyPR(pr, "robin")
	require.Equal(t, "FAILURE", alert.CIState)
	require.Equal(t, 1, alert.FailedChecks)

	// In-list merge triggers Merged alert.
	store.AcknowledgeMyPR(pr)
	pr.State = "MERGED"
	alert = store.ReconcileMyPR(pr, "robin")
	require.True(t, alert.Merged)

	require.NoError(t, store.Flush())

	// Reload from disk and verify unread Merged alert survives restart.
	reloaded := NewPRStateStoreForTesting(path)
	require.NoError(t, reloaded.load())
	alert = reloaded.ReconcileMyPR(pr, "robin")
	require.True(t, alert.Merged)
}

func TestPRStateStore_VanishedMergedAndClosedPRs(t *testing.T) {
	store := NewPRStateStoreForTesting(filepath.Join(t.TempDir(), "pr-state.json"))
	t.Cleanup(func() { _ = store.Flush() })
	filterKey := "is:open author:@me"

	pr1 := makeTestPR("owner/repo", 1, "robin", "OPEN", "s1", "SUCCESS", 0)
	pr2 := makeTestPR("owner/repo", 2, "robin", "OPEN", "s2", "SUCCESS", 0)
	pr2.Url = "https://github.com/owner/repo/pull/2"
	pr3 := makeTestPR("owner/repo", 3, "robin", "OPEN", "s3", "SUCCESS", 0)
	pr3.Url = "https://github.com/owner/repo/pull/3"

	vanished := store.DiffAndUpdateFilterOpen(filterKey, []PullRequestData{pr1, pr2, pr3})
	require.Empty(t, vanished)

	// Next fetch: pr2 and pr3 vanished from is:open results.
	vanished = store.DiffAndUpdateFilterOpen(filterKey, []PullRequestData{pr1})
	require.Len(t, vanished, 2)

	// pr2 merged, pr3 closed.
	pr2.State = "MERGED"
	require.True(t, store.RecordVanishedMergedPR(pr2, filterKey))
	store.MarkVanishedClosedPR(pr3.Key())

	merged := store.UnacknowledgedMergedPRsForFilter(filterKey)
	require.Len(t, merged, 1)
	require.Equal(t, 2, merged[0].Number)

	// Acknowledging pr2 removes synthetic merged PR.
	store.AcknowledgeMyPR(pr2)
	require.Empty(t, store.UnacknowledgedMergedPRsForFilter(filterKey))

	// BumpSelfComment & MarkSelfMerged work on tracked PR.
	store.ReconcileMyPR(pr1, "robin")
	store.BumpSelfComment(pr1.Key())
	pr1.Comments.TotalCount = 1
	require.False(t, store.ReconcileMyPR(pr1, "robin").HasAlert())

	store.MarkSelfMerged(pr1.Key())
	pr1.State = "MERGED"
	require.False(t, store.ReconcileMyPR(pr1, "robin").Merged)
}

func TestPRStateStore_ReviewedHidingAndResurfacing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pr-state.json")
	store := NewPRStateStoreForTesting(path)
	t.Cleanup(func() { _ = store.Flush() })

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store.nowFn = func() time.Time { return now }

	// 1. Auto-hide via latestReviews on current head commit when not requested.
	pr := makeTestPR("owner/repo", 50, "alice", "OPEN", "shaA", "SUCCESS", 0)
	pr.LatestReviews.Nodes = []LatestReviewNode{
		{
			Author:    struct{ Login string }{Login: "robin"},
			State:     "APPROVED",
			UpdatedAt: now.Add(-10 * time.Minute),
			Commit:    struct{ Oid string }{Oid: "shaA"},
		},
	}
	hidden, reason := store.ReconcileOtherPR(pr, "robin", false)
	require.True(t, hidden)
	require.Empty(t, reason)

	// 2. Resurface when new commit is pushed.
	now = now.Add(5 * time.Minute)
	pr = makeTestPR("owner/repo", 50, "alice", "OPEN", "shaB", "SUCCESS", 0)
	hidden, reason = store.ReconcileOtherPR(pr, "robin", false)
	require.False(t, hidden)
	require.Equal(t, "new_commits", reason)

	// 3. Manual hide after new review (D keybinding) hides on shaB.
	now = now.Add(5 * time.Minute)
	store.HideReviewedPR(pr, "robin")
	hidden, reason = store.ReconcileOtherPR(pr, "robin", false)
	require.True(t, hidden)
	require.Empty(t, reason)

	// 4. Direct re-request switches PR back to visible.
	now = now.Add(5 * time.Minute)
	pr.ReviewRequests.Nodes = []ReviewRequestNode{
		{
			RequestedReviewer: struct {
				User      RequestedReviewerUser      `graphql:"... on User"`
				Team      RequestedReviewerTeam      `graphql:"... on Team"`
				Bot       RequestedReviewerBot       `graphql:"... on Bot"`
				Mannequin RequestedReviewerMannequin `graphql:"... on Mannequin"`
			}{
				User: RequestedReviewerUser{Login: "robin"},
			},
		},
	}
	hidden, reason = store.ReconcileOtherPR(pr, "robin", false)
	require.False(t, hidden)
	require.Equal(t, "review_requested", reason)

	// Pressing D while stale reviewRequest is still set, then request clears silently -> stays hidden.
	now = now.Add(5 * time.Minute)
	store.HideReviewedPR(pr, "robin")
	pr.ReviewRequests.Nodes = nil
	hidden, reason = store.ReconcileOtherPR(pr, "robin", false)
	require.True(t, hidden)
	require.Empty(t, reason)

	// Timeline team re-request in review-requested section resurfaces even without user node.
	now = now.Add(5 * time.Minute)
	pr.ReviewRequestEvents.Nodes = []ReviewRequestTimelineNode{
		{
			ReviewRequestedEvent: ReviewRequestedEvent{
				CreatedAt: now,
				RequestedReviewer: struct {
					User RequestedReviewerUser `graphql:"... on User"`
					Team RequestedReviewerTeam `graphql:"... on Team"`
				}{
					Team: RequestedReviewerTeam{Slug: "platform"},
				},
			},
		},
	}
	hidden, reason = store.ReconcileOtherPR(pr, "robin", true)
	require.False(t, hidden)
	require.Equal(t, "review_requested", reason)

	// Old latestReviews before ResurfacedAt should NOT immediately re-hide it until a new review arrives.
	pr.LatestReviews.Nodes = []LatestReviewNode{
		{
			Author:    struct{ Login string }{Login: "robin"},
			State:     "APPROVED",
			UpdatedAt: now.Add(-1 * time.Hour),
			Commit:    struct{ Oid string }{Oid: "shaB"},
		},
	}
	hidden, reason = store.ReconcileOtherPR(pr, "robin", true)
	require.False(t, hidden)
	require.Equal(t, "review_requested", reason)

	// ClearResurfacedReason dismisses the badge, UnhideReviewedPR forces shown.
	store.ClearResurfacedReason(pr.Key())
	hidden, reason = store.ReconcileOtherPR(pr, "robin", true)
	require.False(t, hidden)
	require.Empty(t, reason)

	store.HideReviewedPR(pr, "robin")
	store.UnhideReviewedPR(pr.Key())
	hidden, _ = store.ReconcileOtherPR(pr, "robin", false)
	require.False(t, hidden)
}

func TestPRStateStore_PruningOlderThan90Days(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pr-state.json")
	oldTime := time.Now().Add(-95 * 24 * time.Hour)
	recentTime := time.Now().Add(-5 * 24 * time.Hour)

	rawData := prStateFileData{
		MyPRs: map[string]MyPRWatchState{
			"owner/repo#1": {Key: "owner/repo#1", UpdatedAt: oldTime},
			"owner/repo#2": {Key: "owner/repo#2", UpdatedAt: recentTime},
		},
		Reviews: map[string]ReviewHideState{
			"owner/repo#3": {Mode: "hidden", UpdatedAt: oldTime},
			"owner/repo#4": {Mode: "hidden", UpdatedAt: recentTime},
		},
	}
	b, err := json.Marshal(rawData)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, b, 0o644))

	store := NewPRStateStoreForTesting(path)
	require.NoError(t, store.load())
	require.NotContains(t, store.data.MyPRs, "owner/repo#1")
	require.Contains(t, store.data.MyPRs, "owner/repo#2")
	require.NotContains(t, store.data.Reviews, "owner/repo#3")
	require.Contains(t, store.data.Reviews, "owner/repo#4")
}
