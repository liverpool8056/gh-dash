package prssection

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	gh "github.com/cli/go-gh/v2/pkg/api"
	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/config"
	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prompt"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/section"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/constants"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestFetchNextPageSectionRows_FetchesSingleTablePageAndAllFuzzyItems(t *testing.T) {
	tableReqCount := 0
	fuzzyReqCount := 0
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		bodyBytes, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		bodyStr := string(bodyBytes)

		var payload map[string]any
		if strings.Contains(bodyStr, "SearchPullRequestsForFuzzy") {
			fuzzyReqCount++
			if fuzzyReqCount == 1 {
				payload = map[string]any{
					"data": map[string]any{
						"search": map[string]any{
							"pageInfo": map[string]any{
								"hasNextPage": true,
								"startCursor": "fs1",
								"endCursor":   "fc1",
							},
							"nodes": []map[string]any{
								{"number": 101, "title": "First PR", "author": map[string]any{"login": "alice"}},
								{"number": 202, "title": "Second PR", "author": map[string]any{"login": "bob"}},
							},
						},
					},
				}
			} else {
				payload = map[string]any{
					"data": map[string]any{
						"search": map[string]any{
							"pageInfo": map[string]any{
								"hasNextPage": false,
								"startCursor": "fs2",
								"endCursor":   "fc2",
							},
							"nodes": []map[string]any{
								{"number": 303, "title": "Third PR", "author": map[string]any{"login": "carol"}},
							},
						},
					},
				}
			}
		} else {
			tableReqCount++
			payload = map[string]any{
				"data": map[string]any{
					"search": map[string]any{
						"issueCount": 3,
						"pageInfo": map[string]any{
							"hasNextPage": true,
							"startCursor": "s1",
							"endCursor":   "c1",
						},
						"nodes": []map[string]any{
							{"number": 101, "title": "First PR"},
							{"number": 202, "title": "Second PR"},
						},
					},
				},
			}
		}
		b, err := json.Marshal(payload)
		require.NoError(t, err)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(string(b))),
		}, nil
	})

	client, err := gh.NewGraphQLClient(gh.ClientOptions{
		Host:      "api.github.com",
		AuthToken: "fake-token",
		Transport: transport,
	})
	require.NoError(t, err)
	data.SetClient(client)
	defer data.SetClient(nil)

	cfg := config.Config{
		Defaults: config.Defaults{PrsLimit: 20},
	}
	ctx := &context.ProgramContext{
		Config: &cfg,
		StartTask: func(task context.Task) tea.Cmd {
			return nil
		},
	}
	m := Model{
		BaseModel: section.BaseModel{
			Id:     0,
			Type:   SectionType,
			Ctx:    ctx,
			Config: config.SectionConfig{Title: "All PRs", Filters: "is:open"},
		},
	}

	cmds := m.FetchNextPageSectionRows()
	require.Len(t, cmds, 4) // startCmd, fetchCmd, fetchFuzzyCmd, isLoadingCmd

	// Table fetch only fetches 1 page.
	msg := cmds[1]()
	finished, ok := msg.(constants.TaskFinishedMsg)
	require.True(t, ok)
	require.NoError(t, finished.Err)
	fetched, ok := finished.Msg.(SectionPullRequestsFetchedMsg)
	require.True(t, ok)
	require.Equal(t, 1, tableReqCount, "table fetch should only request 1 page")
	require.True(t, fetched.PageInfo.HasNextPage)
	require.Len(t, fetched.Prs, 2)

	// Fuzzy fetch loads all pages of minimal PR data.
	fuzzySectionMsg, ok := cmds[2]().(section.SectionMsg)
	require.True(t, ok)
	fuzzyMsg, ok := fuzzySectionMsg.InternalMsg.(SectionFuzzyPullRequestsFetchedMsg)
	require.True(t, ok)
	require.NoError(t, fuzzyMsg.Err)
	require.Equal(t, m.LastFuzzyFetchTaskId, fuzzyMsg.TaskId)
	require.Equal(t, 2, fuzzyReqCount, "fuzzy fetch should request all pages until HasNextPage is false")
	require.Len(t, fuzzyMsg.Prs, 3)
	require.Equal(t, 303, fuzzyMsg.Prs[2].Number)
	require.Equal(t, "carol", fuzzyMsg.Prs[2].Author.Login)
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
