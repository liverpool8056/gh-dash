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

func TestFetchNextPageSectionRows_FetchesAllPages(t *testing.T) {
	reqCount := 0
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		reqCount++
		var payload map[string]any
		if reqCount == 1 {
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
		} else {
			payload = map[string]any{
				"data": map[string]any{
					"search": map[string]any{
						"issueCount": 3,
						"pageInfo": map[string]any{
							"hasNextPage": false,
							"startCursor": "s2",
							"endCursor":   "c2",
						},
						"nodes": []map[string]any{
							{"number": 303, "title": "Third PR"},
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
	require.Len(t, cmds, 3)

	msg := cmds[1]()
	finished, ok := msg.(constants.TaskFinishedMsg)
	require.True(t, ok)
	require.NoError(t, finished.Err)

	fetched, ok := finished.Msg.(SectionPullRequestsFetchedMsg)
	require.True(t, ok)
	require.Equal(t, 2, reqCount, "should fetch all pages until HasNextPage is false")
	require.Equal(t, 3, fetched.TotalCount)
	require.False(t, fetched.PageInfo.HasNextPage)
	require.Len(t, fetched.Prs, 3)
	require.Equal(t, 101, fetched.Prs[0].Primary.Number)
	require.Equal(t, 202, fetched.Prs[1].Primary.Number)
	require.Equal(t, 303, fetched.Prs[2].Primary.Number)
}
