package prssection

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/log/v2"

	"github.com/dlvhdr/gh-dash/v4/internal/config"
	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/section"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/table"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/tasks"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/constants"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/keys"
	"github.com/dlvhdr/gh-dash/v4/internal/utils"
)

const (
	SectionType      = "pr"
	glyphColumnWidth = 3
)

type Model struct {
	section.BaseModel
	Prs                  []prrow.Data
	FuzzyPrs             []data.FuzzyPullRequestData
	IsFuzzyLoading       bool
	LastFuzzyFetchTaskId string
	LastJumpFetchTaskId  string
	PendingJumpPRNumber  int
	cfg                  config.PrsSectionConfig
}

func NewModel(
	id int,
	ctx *context.ProgramContext,
	cfg config.PrsSectionConfig,
	lastUpdated time.Time,
	createdAt time.Time,
) Model {
	m := Model{}
	m.cfg = cfg
	m.Prs = []prrow.Data{}
	m.BaseModel = section.NewModel(
		ctx,
		section.NewSectionOptions{
			Id:          id,
			Config:      cfg.ToSectionConfig(),
			Type:        SectionType,
			Columns:     GetSectionColumns(cfg, ctx),
			Singular:    m.GetItemSingularForm(),
			Plural:      m.GetItemPluralForm(),
			LastUpdated: lastUpdated,
			CreatedAt:   createdAt,
		},
	)

	return m
}

func (m *Model) Update(msg tea.Msg) (section.Section, tea.Cmd) {
	var cmd tea.Cmd
	var err error

	switch msg := msg.(type) {
	case tea.KeyMsg:

		if m.IsSearchFocused() {
			switch msg.String() {
			case "ctrl+c", "esc":
				m.SearchBar.SetValue(m.SearchValue)
				blinkCmd := m.SetIsSearching(false)
				return m, blinkCmd

			case "enter":
				m.SearchValue = m.SearchBar.Value()
				m.SyncSmartFilterWithSearchValue()
				m.SetIsSearching(false)
				m.ResetRows()
				return m, tea.Batch(m.FetchNextPageSectionRows()...)
			}

			break
		}

		if m.IsPromptConfirmationFocused() {
			switch msg.String() {
			case "ctrl+c", "esc":
				m.PromptConfirmationBox.Reset()
				cmd = m.SetIsPromptConfirmationShown(false)
				return m, cmd

			case "enter":
				input := m.PromptConfirmationBox.Value()
				action := m.GetPromptConfirmationAction()
				pr := m.GetCurrRow()
				sid := tasks.SectionIdentifier{Id: m.Id, Type: SectionType}
				if input == "Y" || input == "y" {
					if k, ok := strings.CutPrefix(action, "custom:"); ok {
						cmd = func() tea.Msg { return constants.CustomKeybindingConfirmedMsg{Key: k} }
					}
					switch action {
					case "close":
						cmd = tasks.ClosePR(m.Ctx, sid, pr)
					case "reopen":
						cmd = tasks.ReopenPR(m.Ctx, sid, pr)
					case "ready":
						cmd = tasks.PRReady(m.Ctx, sid, pr)
					case "merge":
						cmd = tasks.MergePR(m.Ctx, sid, pr)
					case "update":
						cmd = tasks.UpdatePR(m.Ctx, sid, pr)
					case "approveWorkflows":
						cmd = tasks.ApproveWorkflows(m.Ctx, sid, pr)
					}
				}

				m.PromptConfirmationBox.Reset()
				blinkCmd := m.SetIsPromptConfirmationShown(false)

				return m, tea.Batch(cmd, blinkCmd)
			}

			break
		}

		switch {
		case key.Matches(msg, keys.PRKeys.Diff):
			cmd = m.diff()

		case key.Matches(msg, keys.PRKeys.ToggleSmartFiltering):
			before := m.IsFilteredByCurrentRemote

			// If we're filtering by the current repo - we want to remove it
			// If there's no repo filter we want to add the current repo filter.
			if m.HasCurrentRepoNameInConfiguredFilter() || !m.HasRepoNameInConfiguredFilter() {
				m.IsFilteredByCurrentRemote = !before
			}
			log.Debug(
				"toggled smart filtering",
				"before",
				before,
				"after",
				m.IsFilteredByCurrentRemote,
			)
			searchValue := m.GetSearchValue()
			if m.SearchValue != searchValue {
				m.SearchValue = searchValue
				m.SearchBar.SetValue(searchValue)
				m.SetIsSearching(false)
				m.ResetRows()
				return m, tea.Batch(m.FetchNextPageSectionRows()...)
			}

		case key.Matches(msg, keys.PRKeys.Checkout):
			cmd, err = m.checkout()
			if err != nil {
				m.Ctx.Error = err
			}

		case key.Matches(msg, keys.PRKeys.WatchChecks):
			cmd = m.watchChecks()
		}

	case tasks.UpdatePRMsg:
		for i, currPr := range m.Prs {
			if currPr.Primary.Number != msg.PrNumber {
				continue
			}

			if msg.IsClosed != nil {
				if *msg.IsClosed {
					currPr.Primary.State = "CLOSED"
				} else {
					currPr.Primary.State = "OPEN"
				}
			}
			if msg.NewComment != nil {
				currPr.Enriched.Comments.Nodes = append(
					currPr.Enriched.Comments.Nodes, *msg.NewComment)
			}
			if msg.AddedAssignees != nil {
				currPr.Primary.Assignees.Nodes = addAssignees(
					currPr.Primary.Assignees.Nodes, msg.AddedAssignees.Nodes)
			}
			if msg.RemovedAssignees != nil {
				currPr.Primary.Assignees.Nodes = removeAssignees(
					currPr.Primary.Assignees.Nodes, msg.RemovedAssignees.Nodes)
			}
			if msg.Labels != nil {
				currPr.Primary.Labels.Nodes = msg.Labels.Nodes
			}
			if msg.ReadyForReview != nil && *msg.ReadyForReview {
				currPr.Primary.IsDraft = false
			}
			if msg.IsMerged != nil && *msg.IsMerged {
				currPr.Primary.State = "MERGED"
				currPr.Primary.Mergeable = ""
			}
			m.Prs[i] = currPr
			m.SetIsLoading(false)
			m.Table.SetRows(m.BuildRows())
			break
		}

	case SectionPullRequestsFetchedMsg:
		if m.LastFetch.TaskId == msg.TaskId {
			if m.PageInfo != nil {
				for _, pr := range msg.Prs {
					if pr.Primary != nil && m.IndexOfPR(pr.Primary.Number, pr.Primary.Url) >= 0 {
						continue
					}
					m.Prs = append(m.Prs, pr)
				}
			} else {
				m.Prs = msg.Prs
			}
			m.TotalCount = msg.TotalCount
			m.PageInfo = &msg.PageInfo
			m.SetIsLoading(false)
			m.Table.SetRows(m.BuildRows())
			m.Table.SetLastUpdated(time.Now())
			m.UpdateTotalItemsCount(m.TotalCount)
		}

	case SectionSinglePullRequestFetchedMsg:
		if m.LastJumpFetchTaskId == msg.TaskId && msg.Pr.Primary != nil {
			idx := m.IndexOfPR(msg.Pr.Primary.Number, msg.Pr.Primary.Url)
			if idx < 0 {
				m.Prs = append(m.Prs, msg.Pr)
				idx = len(m.Prs) - 1
			}
			m.PendingJumpPRNumber = 0
			m.SelectPRAt(idx)
		}

	case SectionFuzzyPullRequestsFetchedMsg:
		if m.LastFuzzyFetchTaskId == msg.TaskId {
			m.FuzzyPrs = msg.Prs
			m.IsFuzzyLoading = false
		}

	case section.SectionMsg:
		if fuzzyMsg, ok := msg.InternalMsg.(SectionFuzzyPullRequestsFetchedMsg); ok {
			if m.LastFuzzyFetchTaskId == fuzzyMsg.TaskId {
				m.FuzzyPrs = fuzzyMsg.Prs
				m.IsFuzzyLoading = false
			}
		}
	}

	search, searchCmd := m.SearchBar.Update(msg)
	m.Table.SetRows(m.BuildRows())
	m.SearchBar = search

	prompt, promptCmd := m.PromptConfirmationBox.Update(msg)
	m.PromptConfirmationBox = prompt

	table, tableCmd := m.Table.Update(msg)
	m.Table = table

	return m, tea.Batch(cmd, searchCmd, promptCmd, tableCmd)
}

func (m *Model) EnrichPR(data data.EnrichedPullRequestData) {
	for i, currPr := range m.Prs {
		if currPr.Primary.Number != data.Number {
			continue
		}

		m.Prs[i].IsEnriched = true
		m.Prs[i].Enriched = data
	}
}

func GetSectionColumns(
	cfg config.PrsSectionConfig,
	ctx *context.ProgramContext,
) []table.Column {
	dLayout := ctx.Config.Defaults.Layout.Prs
	sLayout := cfg.Layout

	updatedAtLayout := config.MergeColumnConfigs(
		dLayout.UpdatedAt,
		sLayout.UpdatedAt,
	)
	createdAtLayout := config.MergeColumnConfigs(
		dLayout.CreatedAt,
		sLayout.CreatedAt,
	)
	repoLayout := config.MergeColumnConfigs(dLayout.Repo, sLayout.Repo)
	titleLayout := config.MergeColumnConfigs(dLayout.Title, sLayout.Title)
	authorLayout := config.MergeColumnConfigs(dLayout.Author, sLayout.Author)
	assigneesLayout := config.MergeColumnConfigs(
		dLayout.Assignees,
		sLayout.Assignees,
	)
	baseLayout := config.MergeColumnConfigs(dLayout.Base, sLayout.Base)
	numCommentsLayout := config.MergeColumnConfigs(
		dLayout.NumComments,
		sLayout.NumComments,
	)
	reviewStatusLayout := config.MergeColumnConfigs(
		dLayout.ReviewStatus,
		sLayout.ReviewStatus,
	)
	stateLayout := config.MergeColumnConfigs(dLayout.State, sLayout.State)
	ciLayout := config.MergeColumnConfigs(dLayout.Ci, sLayout.Ci)
	labelsLayout := config.MergeColumnConfigs(dLayout.Labels, sLayout.Labels)
	linesLayout := config.MergeColumnConfigs(dLayout.Lines, sLayout.Lines)
	linkedIssuesLayout := config.MergeColumnConfigs(dLayout.LinkedIssues, sLayout.LinkedIssues)
	conflictsLayout := config.MergeColumnConfigs(dLayout.Conflicts, sLayout.Conflicts)

	if !ctx.Config.Theme.Ui.Table.Compact {
		return []table.Column{
			{
				Title:  "",
				Width:  new(glyphColumnWidth),
				Hidden: stateLayout.Hidden,
			},
			{
				Title:  "Title",
				Grow:   utils.BoolPtr(true),
				Hidden: titleLayout.Hidden,
			},
			{
				Title:  constants.LabelsIcon,
				Width:  labelsLayout.Width,
				Hidden: labelsLayout.Hidden,
			},
			{
				Title:  "Assignees",
				Width:  assigneesLayout.Width,
				Hidden: assigneesLayout.Hidden,
			},
			{
				Title:  "Base",
				Width:  baseLayout.Width,
				Hidden: baseLayout.Hidden,
			},
			{
				Title:  constants.IssueIcon,
				Width:  linkedIssuesLayout.Width,
				Hidden: linkedIssuesLayout.Hidden,
			},
			{
				Title:  constants.CommentsIcon,
				Width:  utils.IntPtr(6),
				Hidden: numCommentsLayout.Hidden,
			},
			{
				Title:  "󰯢",
				Width:  new(glyphColumnWidth),
				Hidden: reviewStatusLayout.Hidden,
			},
			{
				Title:  "",
				Width:  &ctx.Styles.PrSection.CiCellWidth,
				Grow:   new(bool),
				Hidden: ciLayout.Hidden,
			},
			{
				Title:  constants.ConflictIcon,
				Width:  conflictsLayout.Width,
				Hidden: conflictsLayout.Hidden,
			},
			{
				Title:  "",
				Width:  linesLayout.Width,
				Hidden: linesLayout.Hidden,
			},
			{
				Title:  "󱦻",
				Width:  updatedAtLayout.Width,
				Hidden: updatedAtLayout.Hidden,
			},
			{
				Title:  "󱡢",
				Width:  createdAtLayout.Width,
				Hidden: createdAtLayout.Hidden,
			},
		}
	}

	return []table.Column{
		{
			Title:  "",
			Width:  new(glyphColumnWidth),
			Hidden: stateLayout.Hidden,
		},
		{
			Title:  "",
			Width:  repoLayout.Width,
			Hidden: repoLayout.Hidden,
		},
		{
			Title:  "Title",
			Grow:   utils.BoolPtr(true),
			Hidden: titleLayout.Hidden,
		},
		{
			Title:  "Author",
			Width:  authorLayout.Width,
			Hidden: authorLayout.Hidden,
		},
		{
			Title:  constants.LabelsIcon,
			Width:  labelsLayout.Width,
			Hidden: labelsLayout.Hidden,
		},
		{
			Title:  "Assignees",
			Width:  assigneesLayout.Width,
			Hidden: assigneesLayout.Hidden,
		},
		{
			Title:  "Base",
			Width:  baseLayout.Width,
			Hidden: baseLayout.Hidden,
		},
		{
			Title:  constants.IssueIcon,
			Width:  linkedIssuesLayout.Width,
			Hidden: linkedIssuesLayout.Hidden,
		},
		{
			Title:  constants.CommentsIcon,
			Width:  utils.IntPtr(6),
			Hidden: numCommentsLayout.Hidden,
		},
		{
			Title:  "󰯢",
			Width:  new(glyphColumnWidth),
			Hidden: reviewStatusLayout.Hidden,
		},
		{
			Title:  "",
			Width:  &ctx.Styles.PrSection.CiCellWidth,
			Grow:   new(bool),
			Hidden: ciLayout.Hidden,
		},
		{
			Title:  constants.ConflictIcon,
			Width:  conflictsLayout.Width,
			Hidden: conflictsLayout.Hidden,
		},
		{
			Title:  "",
			Width:  linesLayout.Width,
			Hidden: linesLayout.Hidden,
		},
		{
			Title:  "󱦻",
			Width:  updatedAtLayout.Width,
			Hidden: updatedAtLayout.Hidden,
		},
		{
			Title:  "󱡢",
			Width:  createdAtLayout.Width,
			Hidden: createdAtLayout.Hidden,
		},
	}
}

type openPRRef struct {
	number  int
	baseRef string
}

type openPRIndex struct {
	byHead   map[string]map[string]openPRRef
	hasChild map[string]map[string]bool
}

func buildOpenPRIndex(prs []prrow.Data) openPRIndex {
	idx := openPRIndex{
		byHead:   map[string]map[string]openPRRef{},
		hasChild: map[string]map[string]bool{},
	}
	for _, pr := range prs {
		if pr.Primary == nil || pr.Primary.State != "OPEN" {
			continue
		}
		repo := pr.Primary.Repository.NameWithOwner
		if idx.byHead[repo] == nil {
			idx.byHead[repo] = map[string]openPRRef{}
		}
		head := pr.Primary.HeadRefName
		if existing, ok := idx.byHead[repo][head]; !ok || pr.Primary.Number < existing.number {
			idx.byHead[repo][head] = openPRRef{
				number:  pr.Primary.Number,
				baseRef: pr.Primary.BaseRefName,
			}
		}
		if pr.Primary.BaseRefName != head {
			if idx.hasChild[repo] == nil {
				idx.hasChild[repo] = map[string]bool{}
			}
			idx.hasChild[repo][pr.Primary.BaseRefName] = true
		}
	}
	return idx
}

// resolveStackInfo walks up BaseRefName -> HeadRefName links among open PRs in
// the same repo. It returns whether the PR is part of a stack (either stacked on
// another open PR or the bottom PR of a stack), the bottom (root) PR number,
// and the 1-indexed position in the stack.
func resolveStackInfo(
	pr *data.PullRequestData,
	idx openPRIndex,
) (isStacked bool, rootNumber int, position int) {
	if pr == nil || pr.State != "OPEN" {
		return false, 0, 0
	}
	repo := pr.Repository.NameWithOwner
	repoRefs := idx.byHead[repo]
	if len(repoRefs) == 0 {
		return false, 0, 0
	}

	visited := map[int]bool{pr.Number: true}
	root := pr.Number
	pos := 1
	baseRef := pr.BaseRefName
	for {
		parent, ok := repoRefs[baseRef]
		if !ok || visited[parent.number] {
			break
		}
		visited[parent.number] = true
		root = parent.number
		pos++
		baseRef = parent.baseRef
	}
	if pos <= 1 && !idx.hasChild[repo][pr.HeadRefName] {
		return false, 0, 0
	}
	return true, root, pos
}

func (m Model) BuildRows() []table.Row {
	var rows []table.Row
	currItem := m.Table.GetCurrItem()
	openIdx := buildOpenPRIndex(m.Prs)
	for i, currPr := range m.Prs {
		stacked, stackRoot, stackPos := resolveStackInfo(currPr.Primary, openIdx)
		prModel := prrow.PullRequest{
			Ctx:             m.Ctx,
			Data:            &currPr,
			Columns:         m.Table.Columns,
			ShowAuthorIcon:  m.ShowAuthorIcon,
			IsStacked:       stacked,
			StackRootNumber: stackRoot,
			StackPosition:   stackPos,
		}
		rows = append(
			rows,
			prModel.ToTableRow(currItem == i),
		)
	}

	if rows == nil {
		rows = []table.Row{}
	}

	return rows
}

func (m *Model) NumRows() int {
	return len(m.Prs)
}

type SectionPullRequestsFetchedMsg struct {
	Prs        []prrow.Data
	TotalCount int
	PageInfo   data.PageInfo
	TaskId     string
}

type SectionFuzzyPullRequestsFetchedMsg struct {
	Prs    []data.FuzzyPullRequestData
	TaskId string
	Err    error
}

type SectionSinglePullRequestFetchedMsg struct {
	Pr     prrow.Data
	TaskId string
}

func (m *Model) GetCurrRow() data.RowData {
	idx := m.Table.GetCurrItem()
	if idx < 0 || idx >= len(m.Prs) {
		return nil
	}
	pr := m.Prs[idx]
	return &pr
}

func (m *Model) SelectPRAt(idx int) {
	if idx < 0 || idx >= len(m.Prs) {
		return
	}
	m.Table.SetCurrItem(idx)
	m.Table.SetRows(m.BuildRows())
	m.Table.SetCurrItem(idx)
}

// IndexOfPRNumber returns the slice index of the PR with prNumber in m.Prs, or -1.
func (m *Model) IndexOfPRNumber(prNumber int) int {
	return m.IndexOfPR(prNumber, "")
}

// IndexOfPR returns the slice index of the PR matching prUrl (when non-empty) or prNumber in m.Prs, or -1.
func (m *Model) IndexOfPR(prNumber int, prUrl string) int {
	if prUrl != "" {
		for i, pr := range m.Prs {
			if pr.Primary != nil && pr.Primary.Url == prUrl {
				return i
			}
		}
	}
	for i, pr := range m.Prs {
		if pr.Primary != nil && pr.Primary.Number == prNumber {
			return i
		}
	}
	return -1
}

// CurrPRNumber returns the PR number of the currently selected row, or 0 if none.
func (m *Model) CurrPRNumber() int {
	idx := m.Table.GetCurrItem()
	if idx < 0 || idx >= len(m.Prs) || m.Prs[idx].Primary == nil {
		return 0
	}
	return m.Prs[idx].Primary.Number
}

func (m *Model) FetchNextPageSectionRows() []tea.Cmd {
	return m.fetchNextPageSectionRows(0)
}

// FetchNextPageWithLimit fetches the next table page using limitOverride when > 0.
func (m *Model) FetchNextPageWithLimit(limitOverride int) []tea.Cmd {
	return m.fetchNextPageSectionRows(limitOverride)
}

func (m *Model) fetchNextPageSectionRows(limitOverride int) []tea.Cmd {
	if m == nil {
		return nil
	}

	// this isn't the first page and there isn't a next page
	if m.PageInfo != nil && !m.PageInfo.HasNextPage {
		return nil
	}

	var cmds []tea.Cmd

	startCursor := time.Now().String()
	if m.PageInfo != nil {
		startCursor = m.PageInfo.StartCursor
	}
	taskId := fmt.Sprintf("fetching_prs_%d_%s", m.Id, startCursor)
	m.LastFetch.TaskId = taskId
	m.LastFetch.At = time.Now()
	startText := fmt.Sprintf(`Fetching PRs for "%s"`, m.Config.Title)
	finishedText := fmt.Sprintf(`PRs for "%s" have been fetched`, m.Config.Title)
	if m.PendingJumpPRNumber > 0 {
		startText = fmt.Sprintf("Loading PR #%d...", m.PendingJumpPRNumber)
		finishedText = fmt.Sprintf("Loaded PR #%d", m.PendingJumpPRNumber)
	}
	task := context.Task{
		Id:           taskId,
		StartText:    startText,
		FinishedText: finishedText,
		State:        context.TaskStart,
		Error:        nil,
	}
	startCmd := m.Ctx.StartTask(task)
	cmds = append(cmds, startCmd)

	filters := m.GetFilters()
	initialPageInfo := m.PageInfo
	limit := m.Config.Limit
	if limit == nil {
		limit = &m.Ctx.Config.Defaults.PrsLimit
	}
	effectiveLimit := *limit
	if limitOverride > 0 {
		effectiveLimit = limitOverride
	}

	fetchCmd := func() tea.Msg {
		res, err := data.FetchPullRequests(filters, effectiveLimit, initialPageInfo)
		if err != nil {
			return constants.TaskFinishedMsg{
				SectionId:   m.Id,
				SectionType: m.Type,
				TaskId:      taskId,
				Err:         err,
			}
		}

		prs := make([]prrow.Data, 0, len(res.Prs))
		for _, pr := range res.Prs {
			prs = append(prs, prrow.Data{Primary: &pr})
		}
		return constants.TaskFinishedMsg{
			SectionId:   m.Id,
			SectionType: m.Type,
			TaskId:      taskId,
			Msg: SectionPullRequestsFetchedMsg{
				Prs:        prs,
				TotalCount: res.TotalCount,
				PageInfo:   res.PageInfo,
				TaskId:     taskId,
			},
		}
	}
	cmds = append(cmds, fetchCmd)

	if initialPageInfo == nil {
		fuzzyTaskId := fmt.Sprintf("fetching_fuzzy_prs_%d_%s", m.Id, startCursor)
		m.LastFuzzyFetchTaskId = fuzzyTaskId
		m.IsFuzzyLoading = true
		m.FuzzyPrs = nil
		sectionId := m.Id
		sectionType := m.Type
		cmds = append(cmds, func() tea.Msg {
			fuzzyPrs, err := data.FetchPullRequestsForFuzzy(filters)
			return section.SectionMsg{
				Id:   sectionId,
				Type: sectionType,
				InternalMsg: SectionFuzzyPullRequestsFetchedMsg{
					Prs:    fuzzyPrs,
					TaskId: fuzzyTaskId,
					Err:    err,
				},
			}
		})
	}

	if len(m.Prs) == 0 || m.PendingJumpPRNumber == 0 {
		cmds = append(cmds, m.SetIsLoading(true))
	}

	return cmds
}

// FetchAndSelectPRByUrl fetches a single unloaded PR by URL without blanking the table.
func (m *Model) FetchAndSelectPRByUrl(prNumber int, prUrl string) []tea.Cmd {
	if m == nil || prUrl == "" {
		return nil
	}
	taskId := fmt.Sprintf("fetching_single_pr_%d_%d", m.Id, prNumber)
	m.LastJumpFetchTaskId = taskId
	m.PendingJumpPRNumber = prNumber
	task := context.Task{
		Id:           taskId,
		StartText:    fmt.Sprintf("Loading PR #%d...", prNumber),
		FinishedText: fmt.Sprintf("Loaded PR #%d", prNumber),
		State:        context.TaskStart,
		Error:        nil,
	}
	startCmd := m.Ctx.StartTask(task)
	sectionId := m.Id
	sectionType := m.Type
	fetchCmd := func() tea.Msg {
		pr, err := data.FetchPullRequestRow(prUrl)
		if err != nil {
			return constants.TaskFinishedMsg{
				SectionId:   sectionId,
				SectionType: sectionType,
				TaskId:      taskId,
				Err:         err,
			}
		}
		return constants.TaskFinishedMsg{
			SectionId:   sectionId,
			SectionType: sectionType,
			TaskId:      taskId,
			Msg: SectionSinglePullRequestFetchedMsg{
				Pr:     prrow.Data{Primary: &pr},
				TaskId: taskId,
			},
		}
	}
	return []tea.Cmd{startCmd, fetchCmd}
}

func (m *Model) ResetRows() {
	m.Prs = nil
	m.FuzzyPrs = nil
	m.IsFuzzyLoading = false
	m.LastJumpFetchTaskId = ""
	m.PendingJumpPRNumber = 0
	m.BaseModel.ResetRows()
}

func InitSections(ctx *context.ProgramContext) []section.Section {
	sections := make([]section.Section, len(ctx.Config.PRSections))
	for i, sectionConfig := range ctx.Config.PRSections {
		sections[i] = new(NewModel(
			i,
			ctx,
			sectionConfig,
			time.Now(),
			time.Now(),
		))
	}

	return sections
}

func FetchAllSections(
	ctx *context.ProgramContext,
	sections []section.Section,
) tea.Cmd {
	fetchPRsCmds := make([]tea.Cmd, 0)
	prSections := section.ToImplSections[*Model](sections)
	for _, prSection := range prSections {
		prSection.SetLastUpdated(time.Now())
		prSection.SetCreatedAt(time.Now())
		prSection.PageInfo = nil
		fetchPRsCmds = append(fetchPRsCmds, prSection.FetchNextPageSectionRows()...)
	}

	return tea.Batch(fetchPRsCmds...)
}

func addAssignees(assignees, addedAssignees []data.Assignee) []data.Assignee {
	newAssignees := assignees
	for _, assignee := range addedAssignees {
		if !assigneesContains(newAssignees, assignee) {
			newAssignees = append(newAssignees, assignee)
		}
	}

	return newAssignees
}

func removeAssignees(
	assignees, removedAssignees []data.Assignee,
) []data.Assignee {
	newAssignees := []data.Assignee{}
	for _, assignee := range assignees {
		if !assigneesContains(removedAssignees, assignee) {
			newAssignees = append(newAssignees, assignee)
		}
	}

	return newAssignees
}

func assigneesContains(assignees []data.Assignee, assignee data.Assignee) bool {
	return slices.Contains(assignees, assignee)
}

func (m Model) GetItemSingularForm() string {
	return "PR"
}

func (m Model) GetItemPluralForm() string {
	return "PRs"
}

func (m Model) GetTotalCount() int {
	return m.TotalCount
}

func (m Model) GetPagerContent() string {
	pagerContent := ""
	timeElapsed := utils.TimeElapsed(m.LastUpdated())
	if timeElapsed == "now" {
		timeElapsed = "just now"
	} else {
		timeElapsed = fmt.Sprintf("~%v ago", timeElapsed)
	}
	if m.TotalCount > 0 {
		pagerContent = fmt.Sprintf(
			"%v Updated %v • %v %v/%v (fetched %v)",
			constants.WaitingIcon,
			timeElapsed,
			m.SingularForm,
			m.Table.GetCurrItem()+1,
			m.TotalCount,
			len(m.Table.Rows),
		)
	}
	pager := m.Ctx.Styles.ListViewPort.PagerStyle.Render(pagerContent)
	return pager
}

func (m *Model) ConfigGetter() config.SectionConfig {
	return m.cfg.ToSectionConfig()
}
