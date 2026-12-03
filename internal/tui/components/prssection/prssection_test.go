package prssection

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prompt"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/section"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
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

func makeStackPR(repo string, number int, state, head, base string) prrow.Data {
	return prrow.Data{
		Primary: &data.PullRequestData{
			Number:      number,
			State:       state,
			HeadRefName: head,
			BaseRefName: base,
			Repository:  data.Repository{NameWithOwner: repo},
		},
	}
}

func TestResolveStackInfo(t *testing.T) {
	prs := []prrow.Data{
		makeStackPR("owner/repo", 100, "OPEN", "feat-1", "main"),
		makeStackPR("owner/repo", 101, "OPEN", "feat-2", "feat-1"),
		makeStackPR("owner/repo", 102, "OPEN", "feat-3", "feat-2"),
		makeStackPR("owner/other", 200, "OPEN", "feat-2", "feat-1"),
		makeStackPR("owner/repo", 103, "MERGED", "merged-base", "main"),
		makeStackPR("owner/repo", 104, "OPEN", "on-merged", "merged-base"),
		makeStackPR("owner/repo", 300, "OPEN", "cycle-a", "cycle-b"),
		makeStackPR("owner/repo", 301, "OPEN", "cycle-b", "cycle-a"),
		makeStackPR("owner/repo", 400, "OPEN", "standalone", "main"),
	}

	openIdx := buildOpenPRIndex(prs)

	// Bottom PR of the stack gets root=100, pos=1.
	stacked, root, pos := resolveStackInfo(prs[0].Primary, openIdx)
	require.True(t, stacked)
	require.Equal(t, 100, root)
	require.Equal(t, 1, pos)

	// Second PR in stack.
	stacked, root, pos = resolveStackInfo(prs[1].Primary, openIdx)
	require.True(t, stacked)
	require.Equal(t, 100, root)
	require.Equal(t, 2, pos)

	// Third PR in stack points back to bottom PR 100 at position 3.
	stacked, root, pos = resolveStackInfo(prs[2].Primary, openIdx)
	require.True(t, stacked)
	require.Equal(t, 100, root)
	require.Equal(t, 3, pos)

	// Different repo with same branch names is not stacked.
	stacked, root, pos = resolveStackInfo(prs[3].Primary, openIdx)
	require.False(t, stacked)
	require.Equal(t, 0, root)
	require.Equal(t, 0, pos)

	// Base PR is MERGED, so child is not treated as stacked.
	stacked, root, pos = resolveStackInfo(prs[5].Primary, openIdx)
	require.False(t, stacked)
	require.Equal(t, 0, root)
	require.Equal(t, 0, pos)

	// Cycle terminates safely.
	stacked, root, pos = resolveStackInfo(prs[6].Primary, openIdx)
	require.True(t, stacked)
	require.Equal(t, 301, root)
	require.Equal(t, 2, pos)

	// Standalone PR is not stacked.
	stacked, root, pos = resolveStackInfo(prs[8].Primary, openIdx)
	require.False(t, stacked)
	require.Equal(t, 0, root)
	require.Equal(t, 0, pos)
}
>>>>>>> 398548a (fixup! feat(prs): show stacked PR icon when base branch matches another open PR)
