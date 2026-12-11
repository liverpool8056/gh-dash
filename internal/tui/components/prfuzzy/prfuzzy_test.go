package prfuzzy

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/theme"
)

func testContext(w, h int) *context.ProgramContext {
	ctx := &context.ProgramContext{
		ScreenWidth:  w,
		ScreenHeight: h,
		Theme:        *theme.DefaultTheme,
		Styles:       context.DefaultStyles,
	}
	return ctx
}

func makePR(num int, author, title string) prrow.Data {
	pr := &data.PullRequestData{
		Number: num,
		Title:  title,
	}
	pr.Author.Login = author
	return prrow.Data{Primary: pr}
}

func samplePRs() []prrow.Data {
	return []prrow.Data{
		makePR(420, "bob", "Refactor webhook dispatcher"),
		makePR(42, "alice", "Auth fix retry"),
		makePR(108, "alice-dev", "Add metrics endpoint"),
		makePR(77, "charlie", "支持中文标题和 fuzzy 搜索"),
	}
}

func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestFuzzyMatchByNumberAuthorTitleAndMultiToken(t *testing.T) {
	m := NewModel(testContext(100, 30))

	// Exact number beats prefix number (42 before 420)
	m.Open("Open PRs", samplePRs(), 0)
	typeText(&m, "42")
	if len(m.matches) != 2 {
		t.Fatalf("expected 2 matches for '42', got %d", len(m.matches))
	}
	if got := m.items[m.matches[0].itemIndex].number; got != 42 {
		t.Errorf("expected exact PR #42 first, got #%d", got)
	}

	// #42 exact match
	m.Open("Open PRs", samplePRs(), 0)
	typeText(&m, "#42")
	if len(m.matches) == 0 || m.items[m.matches[0].itemIndex].number != 42 {
		t.Fatalf("expected PR #42 first for '#42', got %+v", m.matches)
	}

	// Author match & exact author boost
	m.Open("Open PRs", samplePRs(), 0)
	typeText(&m, "alice")
	if len(m.matches) != 2 {
		t.Fatalf("expected 2 matches for 'alice', got %d", len(m.matches))
	}
	if got := m.items[m.matches[0].itemIndex].author; got != "alice" {
		t.Errorf("expected exact author 'alice' first, got %q", got)
	}

	m.Open("Open PRs", samplePRs(), 0)
	typeText(&m, "@alic")
	if len(m.matches) != 2 {
		t.Fatalf("expected 2 matches for '@alic', got %d", len(m.matches))
	}

	// Title fuzzy subsequence
	m.Open("Open PRs", samplePRs(), 0)
	typeText(&m, "aufr")
	if len(m.matches) == 0 || m.items[m.matches[0].itemIndex].number != 42 {
		t.Fatalf("expected PR #42 for title subsequence 'aufr', got %+v", m.matches)
	}

	// Multi-token in both orders
	for _, q := range []string{"alice auth", "auth alice"} {
		m.Open("Open PRs", samplePRs(), 0)
		typeText(&m, q)
		if len(m.matches) != 1 || m.items[m.matches[0].itemIndex].number != 42 {
			t.Fatalf("expected single match #42 for %q, got %+v", q, m.matches)
		}
	}
}

func TestUTF8TitleRenderAndSearch(t *testing.T) {
	m := NewModel(testContext(60, 24))
	m.Open("Open PRs", samplePRs(), 0)
	typeText(&m, "中文")
	if len(m.matches) != 1 || m.items[m.matches[0].itemIndex].number != 77 {
		t.Fatalf("expected PR #77 for '中文', got %+v", m.matches)
	}

	view := m.View()
	plain := ansi.Strip(view)
	if !strings.Contains(plain, "#77") || !strings.Contains(plain, "charlie") {
		t.Errorf("expected rendered view to contain '#77' and 'charlie', got:\n%s", plain)
	}
}

func TestNavigationConfirmAndCancel(t *testing.T) {
	m := NewModel(testContext(100, 30))
	m.Open("Open PRs", samplePRs(), 1)
	if m.selected != 1 {
		t.Fatalf("expected initial selection on currentIdx=1, got %d", m.selected)
	}

	// Wrap around backwards with up / ctrl+p / ctrl+k
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.selected != 0 {
		t.Fatalf("expected selected=0 after Up, got %d", m.selected)
	}
	m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.selected != len(m.matches)-1 {
		t.Fatalf("expected wrap-around to %d, got %d", len(m.matches)-1, m.selected)
	}

	// Down / ctrl+n wraps forward back to 0, then 1, then 2
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.selected != 0 {
		t.Fatalf("expected wrap-around to 0, got %d", m.selected)
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	if m.selected != 2 {
		t.Fatalf("expected selected=2, got %d", m.selected)
	}

	// Enter confirms original prIndex
	idx, confirmed, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !confirmed || idx != 2 {
		t.Fatalf("expected confirmed=true idx=2, got confirmed=%v idx=%d", confirmed, idx)
	}
	if m.IsOpen() {
		t.Errorf("expected modal closed after Enter")
	}

	// Esc, alt+/, and ÷ close without confirming
	for _, closeMsg := range []tea.KeyPressMsg{
		{Code: tea.KeyEscape},
		{Code: '/', Mod: tea.ModAlt},
		{Code: '÷', Text: "÷"},
	} {
		m.Open("Open PRs", samplePRs(), 0)
		idx, confirmed, _ = m.Update(closeMsg)
		if confirmed || idx != -1 || m.IsOpen() {
			t.Errorf("expected %v to close without confirming, got idx=%d confirmed=%v open=%v",
				closeMsg, idx, confirmed, m.IsOpen())
		}
	}
}

func TestEmptyAndNilPrimaryPRs(t *testing.T) {
	m := NewModel(testContext(40, 12))
	prs := []prrow.Data{{Primary: nil}, makePR(9, "dana", "Only valid PR")}
	m.Open("Emptyish", prs, 0)
	if len(m.items) != 1 || m.items[0].prIndex != 1 {
		t.Fatalf("expected 1 valid item with prIndex=1, got %+v", m.items)
	}
	if view := m.View(); view == "" {
		t.Errorf("expected non-empty view")
	}

	m.Open("Empty", nil, 0)
	if !strings.Contains(ansi.Strip(m.View()), "No PRs loaded in this tab") {
		t.Errorf("expected empty tab message, got:\n%s", ansi.Strip(m.View()))
	}
	idx, confirmed, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if confirmed || idx != -1 || m.IsOpen() {
		t.Errorf("expected Enter on empty list to close without confirming")
	}
}

func TestLoadingIndicatorAndSetItems(t *testing.T) {
	m := NewModel(testContext(100, 30))

	// Empty list while loading
	m.Open("Open PRs", nil, 0)
	m.SetLoading(true, 10)
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "Loading PRs") || !strings.Contains(plain, "loading 10") {
		t.Errorf("expected loading indicator for empty items, got:\n%s", plain)
	}

	// Partial items loaded, query matches nothing yet while still loading
	m.SetItems(samplePRs())
	typeText(&m, "999")
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, "No matching PRs yet (loading more") {
		t.Errorf("expected loading-more no-match message, got:\n%s", plain)
	}

	// New page arrives containing #999 and finishes loading
	more := append(samplePRs(), makePR(999, "eve", "Late page PR"))
	m.SetItems(more)
	m.SetLoading(false, len(more))
	if len(m.matches) != 1 || m.items[m.matches[0].itemIndex].number != 999 {
		t.Fatalf("expected #999 to match after SetItems, got %+v", m.matches)
	}
	plain = ansi.Strip(m.View())
	if strings.Contains(plain, "loading") {
		t.Errorf("expected loading indicator cleared, got:\n%s", plain)
	}
}
