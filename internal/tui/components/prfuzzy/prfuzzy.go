package prfuzzy

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/compat"
	"github.com/charmbracelet/x/ansi"
	"github.com/sahilm/fuzzy"

	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/constants"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
)

type prItem struct {
	prIndex     int
	number      int
	url         string
	author      string
	title       string
	searchText  string
	numberEnd   int
	authorStart int
	authorEnd   int
}

type prMatch struct {
	itemIndex    int
	score        int
	matchedBytes map[int]bool
}

// Model is an in-tab fuzzy finder modal for filtering and jumping to a PR.
type Model struct {
	ctx          *context.ProgramContext
	open         bool
	sectionTitle string
	input        textinput.Model
	items        []prItem
	matches      []prMatch
	selected     int
	scrollOffset int
	loading           bool
	totalCount        int
	confirmedPRNumber int
	confirmedPRUrl    string
}

// NewModel constructs a closed PR fuzzy-finder modal.
func NewModel(ctx *context.ProgramContext) Model {
	ti := textinput.New()
	ti.Prompt = " "
	ti.Placeholder = "Fuzzy find by #number, @author, or title..."
	applyInputStyles(&ti, ctx)
	ti.Blur()
	ti.CursorStart()

	return Model{
		ctx:   ctx,
		input: ti,
	}
}

func applyInputStyles(ti *textinput.Model, ctx *context.ProgramContext) {
	if ctx == nil {
		return
	}
	base := lipgloss.NewStyle()
	ti.SetStyles(textinput.Styles{
		Focused: textinput.StyleState{
			Placeholder: lipgloss.NewStyle().Foreground(ctx.Theme.FaintText),
			Prompt:      base.Foreground(ctx.Styles.Colors.OpenIssue),
			Text:        base.Foreground(ctx.Theme.PrimaryText),
		},
		Blurred: textinput.StyleState{
			Placeholder: lipgloss.NewStyle().Foreground(ctx.Theme.FaintText),
			Prompt:      base.Foreground(ctx.Theme.SecondaryText),
			Text:        base.Foreground(ctx.Theme.PrimaryText),
		},
		Cursor: textinput.CursorStyle{
			Color: ctx.Theme.PrimaryText,
			Shape: tea.CursorBar,
			Blink: true,
		},
	})
}

// UpdateProgramContext updates the theme/dimensions context reference.
func (m *Model) UpdateProgramContext(ctx *context.ProgramContext) {
	m.ctx = ctx
	applyInputStyles(&m.input, ctx)
}

// IsOpen reports whether the fuzzy finder modal is currently active.
func (m Model) IsOpen() bool {
	return m.open
}

// Open populates the modal with PRs from the active tab and focuses the input.
func (m *Model) Open(sectionTitle string, prs []prrow.Data, currentIdx int) tea.Cmd {
	m.sectionTitle = sectionTitle
	m.open = true
	m.loading = false
	m.confirmedPRNumber = 0
	m.confirmedPRUrl = ""
	m.totalCount = len(prs)
	m.input.SetValue("")
	m.buildItems(prs)
	m.refilter()

	for i, match := range m.matches {
		if m.items[match.itemIndex].prIndex == currentIdx {
			m.selected = i
			break
		}
	}
	m.ensureSelectionVisible()

	cmd := m.input.Focus()
	return tea.Batch(cmd, textinput.Blink)
}

// OpenFuzzy populates the modal with lightweight fuzzy PR summaries and focuses the input.
func (m *Model) OpenFuzzy(sectionTitle string, prs []data.FuzzyPullRequestData, currentPRNumber int) tea.Cmd {
	m.sectionTitle = sectionTitle
	m.open = true
	m.loading = false
	m.confirmedPRNumber = 0
	m.confirmedPRUrl = ""
	m.totalCount = len(prs)
	m.input.SetValue("")
	m.buildFuzzyItems(prs)
	m.refilter()

	if currentPRNumber > 0 {
		for i, match := range m.matches {
			if m.items[match.itemIndex].number == currentPRNumber {
				m.selected = i
				break
			}
		}
	}
	m.ensureSelectionVisible()

	cmd := m.input.Focus()
	return tea.Batch(cmd, textinput.Blink)
}

// SetFuzzyItems refreshes the lightweight fuzzy PR items while keeping the current query.
func (m *Model) SetFuzzyItems(prs []data.FuzzyPullRequestData) {
	if !m.open {
		return
	}
	prevPRNum := 0
	if len(m.matches) > 0 && m.selected >= 0 && m.selected < len(m.matches) {
		prevPRNum = m.items[m.matches[m.selected].itemIndex].number
	}

	m.buildFuzzyItems(prs)
	m.refilter()

	if prevPRNum > 0 {
		for i, match := range m.matches {
			if m.items[match.itemIndex].number == prevPRNum {
				m.selected = i
				break
			}
		}
	}
	m.ensureSelectionVisible()
}

// ConfirmedPRNumber returns the PR number of the last confirmed selection.
func (m Model) ConfirmedPRNumber() int {
	return m.confirmedPRNumber
}

// ConfirmedPRUrl returns the PR URL of the last confirmed selection.
func (m Model) ConfirmedPRUrl() string {
	return m.confirmedPRUrl
}

// SetItems refreshes the PR items while keeping the current search query.
func (m *Model) SetItems(prs []prrow.Data) {
	if !m.open {
		return
	}
	prevPRIdx := -1
	if len(m.matches) > 0 && m.selected >= 0 && m.selected < len(m.matches) {
		prevPRIdx = m.items[m.matches[m.selected].itemIndex].prIndex
	}

	m.buildItems(prs)
	m.refilter()

	if prevPRIdx >= 0 {
		for i, match := range m.matches {
			if m.items[match.itemIndex].prIndex == prevPRIdx {
				m.selected = i
				break
			}
		}
	}
	m.ensureSelectionVisible()
}

// SetLoading updates whether background pages are still being fetched and the total PR count.
func (m *Model) SetLoading(loading bool, totalCount int) {
	m.loading = loading
	m.totalCount = totalCount
}

// Close dismisses the modal and clears temporary search state.
func (m *Model) Close() {
	m.open = false
	m.loading = false
	m.totalCount = 0
	m.input.Blur()
	m.input.SetValue("")
	m.items = nil
	m.matches = nil
	m.selected = 0
	m.scrollOffset = 0
}

func (m *Model) buildItems(prs []prrow.Data) {
	m.items = make([]prItem, 0, len(prs))
	for idx, pr := range prs {
		if pr.Primary == nil {
			continue
		}
		m.items = append(m.items, makePRItem(idx, pr.Primary.Number, pr.Primary.Url, pr.Primary.Author.Login, pr.Primary.Title))
	}
}

func (m *Model) buildFuzzyItems(prs []data.FuzzyPullRequestData) {
	m.items = make([]prItem, 0, len(prs))
	for idx, pr := range prs {
		m.items = append(m.items, makePRItem(idx, pr.Number, pr.Url, pr.Author.Login, pr.Title))
	}
}

func makePRItem(idx, number int, prUrl, author, rawTitle string) prItem {
	title := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(rawTitle)
	numPart := fmt.Sprintf("#%d", number)
	authorPart := fmt.Sprintf("@%s", author)
	searchText := fmt.Sprintf("%s %s %s", numPart, authorPart, title)
	return prItem{
		prIndex:     idx,
		number:      number,
		url:         prUrl,
		author:      author,
		title:       title,
		searchText:  searchText,
		numberEnd:   len(numPart),
		authorStart: len(numPart) + 1,
		authorEnd:   len(numPart) + 1 + len(authorPart),
	}
}

func (m *Model) refilter() {
	q := strings.TrimSpace(m.input.Value())
	if q == "" {
		m.matches = make([]prMatch, len(m.items))
		for i := range m.items {
			m.matches[i] = prMatch{itemIndex: i}
		}
		m.selected = 0
		m.scrollOffset = 0
		return
	}

	tokens := strings.Fields(q)
	matches := make([]prMatch, 0, len(m.items))
	for i, item := range m.items {
		matchedBytes := make(map[int]bool)
		totalScore := 0
		allMatched := true

		for _, tok := range tokens {
			res := fuzzy.Find(tok, []string{item.searchText})
			if len(res) == 0 {
				allMatched = false
				break
			}
			totalScore += res[0].Score
			for _, byteIdx := range res[0].MatchedIndexes {
				matchedBytes[byteIdx] = true
			}
		}
		if !allMatched {
			continue
		}

		if len(tokens) == 1 {
			numToken := strings.TrimPrefix(tokens[0], "#")
			if numToken != "" && strconv.Itoa(item.number) == numToken {
				totalScore += 1000
			}
			authorToken := strings.TrimPrefix(tokens[0], "@")
			if authorToken != "" && strings.EqualFold(item.author, authorToken) {
				totalScore += 500
			}
		}

		matches = append(matches, prMatch{
			itemIndex:    i,
			score:        totalScore,
			matchedBytes: matchedBytes,
		})
	}

	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})

	m.matches = matches
	m.selected = 0
	m.scrollOffset = 0
}

func (m Model) maxVisible() int {
	screenH := 24
	if m.ctx != nil && m.ctx.ScreenHeight > 0 {
		screenH = m.ctx.ScreenHeight
	}
	return min(12, max(4, screenH-10))
}

func (m *Model) ensureSelectionVisible() {
	if len(m.matches) == 0 {
		m.selected = 0
		m.scrollOffset = 0
		return
	}
	if m.selected < 0 {
		m.selected = 0
	} else if m.selected >= len(m.matches) {
		m.selected = len(m.matches) - 1
	}

	visible := m.maxVisible()
	if m.selected < m.scrollOffset {
		m.scrollOffset = m.selected
	} else if m.selected >= m.scrollOffset+visible {
		m.scrollOffset = m.selected - visible + 1
	}
	maxOffset := max(0, len(m.matches)-visible)
	if m.scrollOffset > maxOffset {
		m.scrollOffset = maxOffset
	}
}

// Update handles user input while the modal is open and reports a confirmed PR index.
func (m *Model) Update(msg tea.Msg) (selectedPRIndex int, confirmed bool, cmd tea.Cmd) {
	if !m.open {
		return -1, false, nil
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "ctrl+c", "alt+/", "÷":
			m.Close()
			return -1, false, nil

		case "enter":
			if len(m.matches) > 0 && m.selected >= 0 && m.selected < len(m.matches) {
				item := m.items[m.matches[m.selected].itemIndex]
				prIdx := item.prIndex
				prNum := item.number
				prUrl := item.url
				m.Close()
				m.confirmedPRNumber = prNum
				m.confirmedPRUrl = prUrl
				return prIdx, true, nil
			}
			m.Close()
			return -1, false, nil

		case "down", "ctrl+n", "ctrl+j":
			if len(m.matches) > 0 {
				m.selected = (m.selected + 1) % len(m.matches)
				m.ensureSelectionVisible()
			}
			return -1, false, nil

		case "up", "ctrl+p", "ctrl+k":
			if len(m.matches) > 0 {
				m.selected = (m.selected - 1 + len(m.matches)) % len(m.matches)
				m.ensureSelectionVisible()
			}
			return -1, false, nil

		case "pgdown":
			if len(m.matches) > 0 {
				m.selected = min(len(m.matches)-1, m.selected+m.maxVisible())
				m.ensureSelectionVisible()
			}
			return -1, false, nil

		case "pgup":
			if len(m.matches) > 0 {
				m.selected = max(0, m.selected-m.maxVisible())
				m.ensureSelectionVisible()
			}
			return -1, false, nil

		default:
			prev := m.input.Value()
			m.input, cmd = m.input.Update(msg)
			if m.input.Value() != prev {
				m.refilter()
			}
			return -1, false, cmd
		}

	default:
		m.input, cmd = m.input.Update(msg)
		return -1, false, cmd
	}
}

func (m Model) boxDimensions() (boxWidth, innerWidth int) {
	screenW := 100
	if m.ctx != nil && m.ctx.ScreenWidth > 0 {
		screenW = m.ctx.ScreenWidth
	}
	boxWidth = min(100, max(50, screenW-16))
	if screenW > 2 && boxWidth > screenW-2 {
		boxWidth = screenW - 2
	}
	innerWidth = max(20, boxWidth-4)
	return boxWidth, innerWidth
}

// View renders the centered fuzzy finder overlay, or "" when closed.
func (m *Model) View() string {
	if !m.open {
		return ""
	}

	_, innerWidth := m.boxDimensions()
	m.input.SetWidth(max(10, innerWidth-lipgloss.Width(m.input.Prompt)-1))

	primaryColor := m.ctx.Theme.PrimaryText
	secondaryColor := m.ctx.Theme.SecondaryText
	faintColor := m.ctx.Theme.FaintText
	accentColor := m.ctx.Styles.Colors.OpenIssue
	selectedBgColor := m.ctx.Theme.SelectedBackground

	titleLeft := lipgloss.NewStyle().Bold(true).Foreground(primaryColor).Render("Fuzzy Find PR")
	if m.sectionTitle != "" {
		titleLeft += lipgloss.NewStyle().Foreground(faintColor).Render(" · " + m.sectionTitle)
	}
	countLabel := fmt.Sprintf("%d/%d", len(m.matches), len(m.items))
	if m.loading {
		if m.totalCount > len(m.items) {
			countLabel = fmt.Sprintf("%d/%d · loading %d…", len(m.matches), len(m.items), m.totalCount)
		} else {
			countLabel = fmt.Sprintf("%d/%d · loading…", len(m.matches), len(m.items))
		}
	}
	countText := lipgloss.NewStyle().Foreground(faintColor).
		Render(countLabel)

	leftMax := max(1, innerWidth-lipgloss.Width(countText)-1)
	if lipgloss.Width(titleLeft) > leftMax {
		titleLeft = ansi.Truncate(titleLeft, leftMax, constants.Ellipsis)
	}
	headerGap := max(1, innerWidth-lipgloss.Width(titleLeft)-lipgloss.Width(countText))
	headerLine := titleLeft + strings.Repeat(" ", headerGap) + countText

	divider := lipgloss.NewStyle().Foreground(faintColor).Render(strings.Repeat("─", innerWidth))

	var bodyLines []string
	if len(m.items) == 0 {
		emptyMsg := "  No PRs loaded in this tab"
		if m.loading {
			emptyMsg = "  Loading PRs…"
		}
		bodyLines = append(bodyLines,
			lipgloss.NewStyle().Foreground(faintColor).Width(innerWidth).
				Render(emptyMsg),
		)
	} else if len(m.matches) == 0 {
		noMatchMsg := "  No matching PRs"
		if m.loading {
			noMatchMsg = "  No matching PRs yet (loading more…)"
		}
		bodyLines = append(bodyLines,
			lipgloss.NewStyle().Foreground(faintColor).Width(innerWidth).
				Render(noMatchMsg),
		)
	} else {
		end := min(len(m.matches), m.scrollOffset+m.maxVisible())
		for i := m.scrollOffset; i < end; i++ {
			match := m.matches[i]
			item := m.items[match.itemIndex]
			isSelected := i == m.selected

			bg := lipgloss.NewStyle()
			prefix := "  "
			if isSelected {
				bg = lipgloss.NewStyle().Background(selectedBgColor)
				prefix = bg.Foreground(accentColor).Bold(true).Render(constants.SelectionIcon + " ")
			}

			rowContent := renderHighlightedItem(
				item,
				match.matchedBytes,
				innerWidth-2,
				bg,
				primaryColor,
				secondaryColor,
				faintColor,
				accentColor,
			)
			line := prefix + rowContent
			if pad := innerWidth - lipgloss.Width(line); pad > 0 {
				line += bg.Render(strings.Repeat(" ", pad))
			}
			bodyLines = append(bodyLines, line)
		}
	}

	footerHint := lipgloss.NewStyle().Foreground(faintColor).
		Render(ansi.Truncate("↑/↓ navigate • enter select • esc close", innerWidth, constants.Ellipsis))

	content := lipgloss.JoinVertical(
		lipgloss.Left,
		headerLine,
		m.input.View(),
		divider,
		strings.Join(bodyLines, "\n"),
		divider,
		footerHint,
	)

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(accentColor).
		Padding(0, 1).
		Render(content)
}

func renderHighlightedItem(
	item prItem,
	matchedBytes map[int]bool,
	maxWidth int,
	bg lipgloss.Style,
	primaryColor, secondaryColor, faintColor, accentColor compat.AdaptiveColor,
) string {
	if maxWidth <= 0 {
		return ""
	}

	matchStyle := bg.Bold(true).Foreground(accentColor)
	numberStyle := bg.Foreground(secondaryColor)
	authorStyle := bg.Foreground(faintColor)
	titleStyle := bg.Foreground(primaryColor)
	ellipsisW := ansi.StringWidth(constants.Ellipsis)

	var out strings.Builder
	usedWidth := 0

	for byteIdx, r := range item.searchText {
		rs := string(r)
		rw := ansi.StringWidth(rs)
		if usedWidth+rw > maxWidth {
			if maxWidth >= ellipsisW && usedWidth+ellipsisW <= maxWidth {
				out.WriteString(bg.Foreground(faintColor).Render(constants.Ellipsis))
			}
			break
		}

		var style lipgloss.Style
		switch {
		case matchedBytes[byteIdx]:
			style = matchStyle
		case byteIdx < item.numberEnd:
			style = numberStyle
		case byteIdx >= item.authorStart && byteIdx < item.authorEnd:
			style = authorStyle
		default:
			style = titleStyle
		}
		out.WriteString(style.Render(rs))
		usedWidth += rw
	}

	return out.String()
}
