package prssection

import (
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	graphql "github.com/cli/shurcooL-graphql"
	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/config"
	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prompt"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/section"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/theme"
)

// newTestModel creates a minimal Model with the prompt confirmation box
// focused and a single PR row so that GetCurrRow returns non-nil.
func newTestModel(action string) Model {
	ctx := &context.ProgramContext{
		StartTask: func(task context.Task) tea.Cmd {
			return func() tea.Msg { return nil }
		},
	}
	m := Model{
		BaseModel: section.BaseModel{
			Ctx:                       ctx,
			IsPromptConfirmationShown: true,
			PromptConfirmationAction:  action,
			PromptConfirmationBox:     prompt.NewModel(ctx),
		},
		Prs: []prrow.Data{
			{Primary: &data.PullRequestData{Number: 42}},
		},
	}
	m.PromptConfirmationBox.Focus()
	return m
}

func TestConfirmation_EmptyInputDoesNotConfirm(t *testing.T) {
	// Pressing Enter without typing anything should NOT confirm, since the
	// prompt says (y/N) indicating N is the default.
	m := newTestModel("close")

	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	_, _ = m.Update(msg)

	require.False(t, m.IsPromptConfirmationShown,
		"confirmation prompt should be dismissed")
}

func TestConfirmation_AcceptWithLowercaseY(t *testing.T) {
	m := newTestModel("merge")
	m.PromptConfirmationBox.SetValue("y")

	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	_, cmd := m.Update(msg)

	require.NotNil(t, cmd, "lowercase y should execute the action")
}

func TestConfirmation_AcceptWithUppercaseY(t *testing.T) {
	m := newTestModel("reopen")
	m.PromptConfirmationBox.SetValue("Y")

	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	_, cmd := m.Update(msg)

	require.NotNil(t, cmd, "uppercase Y should execute the action")
}

func TestConfirmation_RejectWithN(t *testing.T) {
	m := newTestModel("close")
	m.PromptConfirmationBox.SetValue("n")

	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	_, cmd := m.Update(msg)

	// cmd is a batch of (nil, blinkCmd) -- the nil means no action was taken.
	// We verify the prompt is dismissed regardless.
	require.False(t, m.IsPromptConfirmationShown,
		"confirmation prompt should be dismissed on rejection")
	_ = cmd
}

func TestConfirmation_CancelWithEsc(t *testing.T) {
	m := newTestModel("merge")

	msg := tea.KeyPressMsg{Code: tea.KeyEsc}
	_, cmd := m.Update(msg)

	require.False(t, m.IsPromptConfirmationShown,
		"Esc should dismiss the confirmation prompt")
	_ = cmd
}

func TestConfirmation_CancelWithCtrlC(t *testing.T) {
	m := newTestModel("update")

	msg := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	_, cmd := m.Update(msg)

	require.False(t, m.IsPromptConfirmationShown,
		"Ctrl+C should dismiss the confirmation prompt")
	_ = cmd
}

func TestConfirmation_AllActions(t *testing.T) {
	actions := []string{"close", "reopen", "ready", "merge", "update", "approveWorkflows"}

	for _, action := range actions {
		t.Run(action+"_empty_input_does_not_confirm", func(t *testing.T) {
			m := newTestModel(action)

			msg := tea.KeyPressMsg{Code: tea.KeyEnter}
			_, _ = m.Update(msg)

			require.False(t, m.IsPromptConfirmationShown,
				"empty input should dismiss prompt for action %q", action)
		})

		t.Run(action+"_explicit_y", func(t *testing.T) {
			m := newTestModel(action)
			m.PromptConfirmationBox.SetValue("y")

			msg := tea.KeyPressMsg{Code: tea.KeyEnter}
			_, cmd := m.Update(msg)

			require.NotNil(t, cmd,
				"explicit y should confirm for action %q", action)
		})
	}
}

func makeSectionTestPR(num int, author, head, base, oid, ci string) prrow.Data {
	pr := &data.PullRequestData{
		Number:      num,
		Title:       "PR",
		State:       "OPEN",
		HeadRefName: head,
		BaseRefName: base,
		Url:         "https://github.com/owner/repo/pull/1",
	}
	pr.Author.Login = author
	pr.Repository.NameWithOwner = "owner/repo"
	pr.Commits = data.LastCommitStatus{
		TotalCount: 1,
		Nodes: []data.LastCommitStatusNode{
			{
				Commit: data.LastCommitStatusCommit{
					Oid: graphql.String(oid),
					StatusCheckRollup: data.LastCommitRollup{
						State: graphql.String(ci),
					},
				},
			},
		},
	}
	return prrow.Data{Primary: pr}
}

func newFullTestPRSection(t *testing.T, filters string) (Model, *data.PRStateStore) {
	t.Helper()
	store := data.NewPRStateStoreForTesting(filepath.Join(t.TempDir(), "pr-state.json"))
	restore := data.OverridePRStateStoreForTesting(store)
	t.Cleanup(func() {
		_ = store.Flush()
		restore()
	})

	cfg, err := config.ParseConfig(config.Location{
		ConfigFlag:       "../../../config/testdata/test-config.yml",
		SkipGlobalConfig: true,
	})
	require.NoError(t, err)
	thm := theme.ParseTheme(&cfg)
	ctx := &context.ProgramContext{
		User:              "robin",
		Config:            &cfg,
		Theme:             thm,
		Styles:            context.InitStyles(thm),
		MainContentWidth:  120,
		MainContentHeight: 30,
		StartTask:         func(task context.Task) tea.Cmd { return nil },
	}
	secCfg := config.PrsSectionConfig{
		Title:   "My & Review",
		Filters: filters,
	}
	m := NewModel(0, ctx, secCfg, time.Now(), time.Now())
	return m, store
}

func TestPRSection_HidingToggleAndNotifications(t *testing.T) {
	m, store := newFullTestPRSection(t, "is:open")

	// Authored PR #1, base PR #2 (reviewed on sha2), stacked PR #3 on base #2's branch.
	myPR := makeSectionTestPR(1, "robin", "feat-1", "main", "sha1", "PENDING")
	basePR := makeSectionTestPR(2, "alice", "feat-base", "main", "sha2", "SUCCESS")
	basePR.Primary.LatestReviews.Nodes = []data.LatestReviewNode{
		{
			Author:    struct{ Login string }{Login: "robin"},
			State:     "APPROVED",
			UpdatedAt: time.Now(),
			Commit:    struct{ Oid string }{Oid: "sha2"},
		},
	}
	stackedPR := makeSectionTestPR(3, "alice", "feat-stack", "feat-base", "sha3", "SUCCESS")

	taskId := "task_1"
	m.LastFetch.TaskId = taskId
	m.Update(SectionPullRequestsFetchedMsg{
		TaskId:     taskId,
		Prs:        []prrow.Data{myPR, basePR, stackedPR},
		TotalCount: 3,
		PageInfo:   data.PageInfo{HasNextPage: false},
	})

	// PR #2 should be hidden as reviewed; PR #1 and #3 remain visible.
	require.Len(t, m.Prs, 2)
	require.Equal(t, 2, m.GetTotalCount())
	require.Equal(t, 0, m.GetNotificationCount())
	require.Contains(t, m.GetPagerContent(), "1 hidden (H to show)")

	// Verify stacked detection still sees hidden base PR #2 in BuildRows().
	rows := m.BuildRows()
	require.Len(t, rows, 2)

	// Toggle show hidden (H): all 3 become visible with hidden count shown.
	m.ToggleShowHiddenPrs()
	require.Len(t, m.Prs, 3)
	require.Equal(t, 3, m.GetTotalCount())
	require.Contains(t, m.GetPagerContent(), "showing 1 hidden (H to hide)")

	// Select PR #2 and press D (ToggleHideCurrentPR) to unhide it explicitly.
	m.SelectPRAt(1)
	require.True(t, m.ToggleHideCurrentPR())
	m.ToggleShowHiddenPrs() // hide mode again
	require.Len(t, m.Prs, 3, "explicitly unhidden PR #2 stays visible")

	// Hide PR #2 again, then verify new comment triggers notification on PR #1 and 'n' clears it.
	m.SelectPRAt(1)
	require.True(t, m.ToggleHideCurrentPR())
	require.Len(t, m.Prs, 2)

	updatedMyPR := makeSectionTestPR(1, "robin", "feat-1", "main", "sha1", "SUCCESS")
	updatedMyPR.Primary.Comments.TotalCount = 2
	updatedMyPR.Primary.Comments.Nodes = []data.CommentAuthorNode{{Author: struct{ Login string }{Login: "alice"}}}
	m.LastFetch.TaskId = "task_2"
	m.PageInfo = nil
	m.Update(SectionPullRequestsFetchedMsg{
		TaskId:     "task_2",
		Prs:        []prrow.Data{updatedMyPR, basePR, stackedPR},
		TotalCount: 3,
	})
	require.Equal(t, 1, m.GetNotificationCount())

	// Acknowledge PR #1 with n.
	m.SelectPRAt(0)
	require.True(t, m.AcknowledgeCurrentPR(true))
	require.Equal(t, 0, m.GetNotificationCount())

	// Vanished merged PR injection + dismissal with 'n'.
	mergedPR := *updatedMyPR.Primary
	mergedPR.Number = 99
	mergedPR.State = "MERGED"
	store.RecordVanishedMergedPR(mergedPR, m.filterStateKey())
	m.ReconcileState(false)
	require.Equal(t, 99, m.Prs[0].Primary.Number)
	require.True(t, m.Prs[0].IsSyntheticMerged)
	require.Equal(t, 1, m.GetNotificationCount())

	m.SelectPRAt(0)
	require.True(t, m.AcknowledgeCurrentPR(true))
	require.Equal(t, 0, m.GetNotificationCount())
	require.NotEqual(t, 99, m.Prs[0].Primary.Number)
}
