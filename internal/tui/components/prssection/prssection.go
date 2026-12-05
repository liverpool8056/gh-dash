package prssection

import (
	"fmt"
	"slices"
	"sort"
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
	Prs                []prrow.Data
	allPrs             []prrow.Data
	cfg                config.PrsSectionConfig
	showHiddenReviewed bool
	hiddenCount        int
	unreadCount        int
	autoFetchPages     int
}

type VanishedPRCheckResult struct {
	Key  string
	PR   data.PullRequestData
	Ok   bool
}

type VanishedPRsCheckedMsg struct {
	SectionId int
	FilterKey string
	Results   []VanishedPRCheckResult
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

		case key.Matches(msg, keys.PRKeys.ToggleShowHiddenPrs):
			m.ToggleShowHiddenPrs()

		case key.Matches(msg, keys.PRKeys.ToggleHidePr):
			m.ToggleHideCurrentPR()

		case key.Matches(msg, keys.PRKeys.MarkPrNotificationRead):
			m.AcknowledgeCurrentPR(true)
		}

	case tasks.UpdatePRMsg:
		m.applyUpdatePRMsg(msg)

	case VanishedPRsCheckedMsg:
		if msg.SectionId == m.Id {
			m.applyVanishedPRsChecked(msg)
		}

	case SectionPullRequestsFetchedMsg:
		if m.LastFetch.TaskId == msg.TaskId {
			isFirstPage := m.PageInfo == nil
			if isFirstPage {
				m.autoFetchPages = 0
				m.allPrs = msg.Prs
			} else {
				m.allPrs = append(m.allPrs, msg.Prs...)
			}
			m.TotalCount = msg.TotalCount
			m.PageInfo = &msg.PageInfo
			m.SetIsLoading(false)
			cmd = m.ReconcileState(isFirstPage)
			m.Table.SetLastUpdated(time.Now())
			if len(m.Prs) == 0 && m.PageInfo.HasNextPage && m.autoFetchPages < 2 {
				m.autoFetchPages++
				cmd = tea.Batch(cmd, tea.Batch(m.FetchNextPageSectionRows()...))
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
	for i, currPr := range m.allPrs {
		if currPr.Primary != nil && currPr.Primary.Number == data.Number {
			m.allPrs[i].IsEnriched = true
			m.allPrs[i].Enriched = data
		}
	}
	for i, currPr := range m.Prs {
		if currPr.Primary != nil && currPr.Primary.Number == data.Number {
			m.Prs[i].IsEnriched = true
			m.Prs[i].Enriched = data
		}
	}
}

func (m *Model) applyUpdatePRMsg(msg tasks.UpdatePRMsg) {
	mutatePR := func(currPr *prrow.Data) {
		if currPr.Primary == nil {
			return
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
			currPr.Primary.Comments.TotalCount++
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
	}

	store := data.GetPRStateStore()
	updatedKey := ""
	var updatedPrimary *data.PullRequestData

	for i := range m.allPrs {
		if m.allPrs[i].Primary != nil && m.allPrs[i].Primary.Number == msg.PrNumber {
			mutatePR(&m.allPrs[i])
			updatedKey = m.allPrs[i].Primary.Key()
			updatedPrimary = m.allPrs[i].Primary
			break
		}
	}

	for i := range m.Prs {
		if m.Prs[i].Primary != nil && m.Prs[i].Primary.Number == msg.PrNumber {
			mutatePR(&m.Prs[i])
			if updatedPrimary == nil {
				updatedKey = m.Prs[i].Primary.Key()
				updatedPrimary = m.Prs[i].Primary
			}
			break
		}
	}

	if updatedPrimary != nil && m.Ctx != nil && m.Ctx.User != "" {
		if msg.NewComment != nil {
			store.BumpSelfComment(updatedKey)
		}
		if msg.IsMerged != nil && *msg.IsMerged {
			store.MarkSelfMerged(updatedKey)
		}
		if msg.IsApproved != nil && *msg.IsApproved &&
			!strings.EqualFold(updatedPrimary.Author.Login, m.Ctx.User) &&
			m.cfg.HideReviewedEnabled() {
			store.HideReviewedPR(*updatedPrimary, m.Ctx.User)
			m.ReconcileState(false)
			m.SetIsLoading(false)
			return
		}
	}

	m.SetIsLoading(false)
	if len(m.allPrs) > 0 {
		m.rebuildVisiblePrs()
	} else {
		m.Table.SetRows(m.BuildRows())
	}
}

func (m *Model) filterStateKey() string {
	return strings.TrimSpace(m.GetFilters())
}

func (m *Model) isReviewRequestedSection() bool {
	return strings.Contains(strings.ToLower(m.GetFilters()), "review-requested:")
}

// ReconcileState evaluates notification and reviewed-PR hiding rules across loaded PRs.
// When checkVanished is true, open authored PRs that disappeared since the last page-1 fetch
// are checked asynchronously to surface newly merged PRs.
func (m *Model) ReconcileState(checkVanished bool) tea.Cmd {
	// Strip previous synthetic rows so reconciliation is idempotent.
	basePrs := make([]prrow.Data, 0, len(m.allPrs))
	for _, pr := range m.allPrs {
		if pr.IsSyntheticMerged {
			continue
		}
		basePrs = append(basePrs, pr)
	}

	if m.Ctx == nil || m.Ctx.User == "" {
		m.allPrs = basePrs
		m.rebuildVisiblePrs()
		m.UpdateTotalItemsCount(m.GetTotalCount())
		return nil
	}

	store := data.GetPRStateStore()
	filterKey := m.filterStateKey()
	present := make(map[string]bool, len(basePrs))
	var openAuthored []data.PullRequestData

	for i := range basePrs {
		pr := &basePrs[i]
		if pr.Primary == nil {
			continue
		}
		present[pr.Primary.Key()] = true

		if strings.EqualFold(pr.Primary.Author.Login, m.Ctx.User) {
			if m.cfg.NotificationsEnabled() {
				pr.Alert = store.ReconcileMyPR(*pr.Primary, m.Ctx.User)
			} else {
				pr.Alert = data.PRAlert{}
			}
			pr.IsHiddenReviewed = false
			if pr.Primary.State == "OPEN" {
				openAuthored = append(openAuthored, *pr.Primary)
			}
		} else {
			pr.Alert = data.PRAlert{}
			if m.cfg.HideReviewedEnabled() {
				isHidden, reason := store.ReconcileOtherPR(*pr.Primary, m.Ctx.User, m.isReviewRequestedSection())
				pr.IsHiddenReviewed = isHidden
				pr.Alert.ResurfacedReason = reason
			} else {
				pr.IsHiddenReviewed = false
			}
		}
	}

	if m.cfg.NotificationsEnabled() {
		mergedList := store.UnacknowledgedMergedPRsForFilter(filterKey)
		sort.SliceStable(mergedList, func(i, j int) bool {
			return mergedList[i].UpdatedAt.After(mergedList[j].UpdatedAt)
		})
		var synthetic []prrow.Data
		for _, mpr := range mergedList {
			if present[mpr.Key()] {
				continue
			}
			mprCopy := mpr
			synthetic = append(synthetic, prrow.Data{
				Primary:           &mprCopy,
				Alert:             data.PRAlert{Merged: true},
				IsSyntheticMerged: true,
			})
		}
		if len(synthetic) > 0 {
			basePrs = append(synthetic, basePrs...)
		}
	}

	m.allPrs = basePrs
	m.rebuildVisiblePrs()
	m.UpdateTotalItemsCount(m.GetTotalCount())

	if checkVanished && m.cfg.NotificationsEnabled() {
		vanished := store.DiffAndUpdateFilterOpen(filterKey, openAuthored)
		if len(vanished) > 0 {
			sectionId := m.Id
			return func() tea.Msg {
				results := make([]VanishedPRCheckResult, 0, len(vanished))
				for _, v := range vanished {
					prData, err := data.FetchPullRequestBasic(v.URL)
					if err != nil {
						log.Debug("Failed to check vanished PR status", "key", v.Key, "err", err)
						continue
					}
					results = append(results, VanishedPRCheckResult{
						Key: v.Key,
						PR:  prData,
						Ok:  true,
					})
				}
				return VanishedPRsCheckedMsg{
					SectionId: sectionId,
					FilterKey: filterKey,
					Results:   results,
				}
			}
		}
	}

	return nil
}

func (m *Model) applyVanishedPRsChecked(msg VanishedPRsCheckedMsg) {
	store := data.GetPRStateStore()
	changed := false
	for _, res := range msg.Results {
		if !res.Ok {
			continue
		}
		switch res.PR.State {
		case "MERGED":
			if store.RecordVanishedMergedPR(res.PR, msg.FilterKey) {
				changed = true
			}
		case "CLOSED":
			store.MarkVanishedClosedPR(res.Key)
		}
	}
	if changed {
		m.ReconcileState(false)
	}
}

func (m *Model) rebuildVisiblePrs() {
	currIdx := m.Table.GetCurrItem()
	selectedKey := ""
	if currIdx >= 0 && currIdx < len(m.Prs) && m.Prs[currIdx].Primary != nil {
		selectedKey = m.Prs[currIdx].Primary.Key()
	}

	visible := make([]prrow.Data, 0, len(m.allPrs))
	m.hiddenCount = 0
	m.unreadCount = 0

	for _, pr := range m.allPrs {
		if pr.IsHiddenReviewed {
			m.hiddenCount++
			if !m.showHiddenReviewed {
				continue
			}
		}
		if pr.Alert.HasAlert() {
			m.unreadCount++
		}
		visible = append(visible, pr)
	}

	m.Prs = visible

	newIdx := 0
	if selectedKey != "" {
		found := false
		for i, pr := range m.Prs {
			if pr.Primary != nil && pr.Primary.Key() == selectedKey {
				newIdx = i
				found = true
				break
			}
		}
		if !found && len(m.Prs) > 0 {
			newIdx = min(currIdx, len(m.Prs)-1)
		}
	} else if len(m.Prs) > 0 {
		newIdx = min(max(0, currIdx), len(m.Prs)-1)
	}

	m.Table.SetRows(m.BuildRows())
	if len(m.Prs) == 0 {
		m.Table.ResetCurrItem()
	} else {
		m.Table.SetCurrItem(newIdx)
		m.Table.SetRows(m.BuildRows())
	}
}

// ToggleShowHiddenPrs flips whether hidden reviewed PRs are displayed in this section.
func (m *Model) ToggleShowHiddenPrs() {
	m.showHiddenReviewed = !m.showHiddenReviewed
	m.rebuildVisiblePrs()
	m.UpdateTotalItemsCount(m.GetTotalCount())
}

// ToggleHideCurrentPR marks the selected non-authored PR as hidden-reviewed, or unhides it when shown via H.
func (m *Model) ToggleHideCurrentPR() bool {
	currRow := m.GetCurrRow()
	prData, ok := currRow.(*prrow.Data)
	if !ok || prData == nil || prData.Primary == nil {
		return false
	}
	if m.Ctx == nil || m.Ctx.User == "" || !m.cfg.HideReviewedEnabled() {
		return false
	}
	if strings.EqualFold(prData.Primary.Author.Login, m.Ctx.User) {
		return false
	}

	store := data.GetPRStateStore()
	if prData.IsHiddenReviewed {
		store.UnhideReviewedPR(prData.Primary.Key())
	} else {
		store.HideReviewedPR(*prData.Primary, m.Ctx.User)
	}
	m.ReconcileState(false)
	return true
}

// AcknowledgeCurrentPR clears alerts on the selected PR. When removeSynthetic is true,
// synthetic merged PRs injected on an is:open tab are also removed from the list.
func (m *Model) AcknowledgeCurrentPR(removeSynthetic bool) bool {
	currIdx := m.Table.GetCurrItem()
	if currIdx < 0 || currIdx >= len(m.Prs) {
		return false
	}
	prData := m.Prs[currIdx]
	if prData.Primary == nil {
		return false
	}

	store := data.GetPRStateStore()
	key := prData.Primary.Key()
	changed := false

	if m.Ctx != nil && m.Ctx.User != "" && strings.EqualFold(prData.Primary.Author.Login, m.Ctx.User) {
		wasAlertOrSynthetic := prData.Alert.HasAlert() || prData.IsSyntheticMerged
		store.AcknowledgeMyPR(*prData.Primary)
		if wasAlertOrSynthetic {
			if removeSynthetic && prData.IsSyntheticMerged {
				for i := range m.allPrs {
					if m.allPrs[i].Primary != nil && m.allPrs[i].Primary.Key() == key && m.allPrs[i].IsSyntheticMerged {
						m.allPrs = slices.Delete(m.allPrs, i, i+1)
						break
					}
				}
			} else {
				for i := range m.allPrs {
					if m.allPrs[i].Primary != nil && m.allPrs[i].Primary.Key() == key {
						m.allPrs[i].Alert = data.PRAlert{}
					}
				}
			}
			changed = true
		}
	} else if prData.Alert.ResurfacedReason != "" {
		store.ClearResurfacedReason(key)
		for i := range m.allPrs {
			if m.allPrs[i].Primary != nil && m.allPrs[i].Primary.Key() == key {
				m.allPrs[i].Alert.ResurfacedReason = ""
			}
		}
		changed = true
	}

	if changed {
		m.rebuildVisiblePrs()
		m.UpdateTotalItemsCount(m.GetTotalCount())
	}
	return changed
}

// GetNotificationCount returns the number of visible PRs with unread notifications or resurface badges.
func (m Model) GetNotificationCount() int {
	return m.unreadCount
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

func (m Model) BuildRows() []table.Row {
	var rows []table.Row
	currItem := m.Table.GetCurrItem()
	stackSource := m.allPrs
	if len(stackSource) == 0 {
		stackSource = m.Prs
	}
	// Per-repo set of head branches of open PRs, to detect stacked PRs.
	openHeadRefs := map[string]map[string]bool{}
	for _, pr := range stackSource {
		if pr.Primary == nil || pr.Primary.State != "OPEN" {
			continue
		}
		repo := pr.Primary.Repository.NameWithOwner
		if openHeadRefs[repo] == nil {
			openHeadRefs[repo] = map[string]bool{}
		}
		openHeadRefs[repo][pr.Primary.HeadRefName] = true
	}
	for i, currPr := range m.Prs {
		stacked := currPr.Primary != nil && currPr.Primary.State == "OPEN" &&
			openHeadRefs[currPr.Primary.Repository.NameWithOwner][currPr.Primary.BaseRefName]
		prModel := prrow.PullRequest{
			Ctx:     m.Ctx,
			Data:    &currPr,
			Columns: m.Table.Columns, ShowAuthorIcon: m.ShowAuthorIcon,
			IsStacked: stacked,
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

func (m *Model) FetchNextPageSectionRows() []tea.Cmd {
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
	task := context.Task{
		Id:        taskId,
		StartText: fmt.Sprintf(`Fetching PRs for "%s"`, m.Config.Title),
		FinishedText: fmt.Sprintf(
			`PRs for "%s" have been fetched`,
			m.Config.Title,
		),
		State: context.TaskStart,
		Error: nil,
	}
	startCmd := m.Ctx.StartTask(task)
	cmds = append(cmds, startCmd)

	fetchCmd := func() tea.Msg {
		limit := m.Config.Limit
		if limit == nil {
			limit = &m.Ctx.Config.Defaults.PrsLimit
		}

		res, err := data.FetchPullRequests(m.GetFilters(), *limit, m.PageInfo)
		if err != nil {
			return constants.TaskFinishedMsg{
				SectionId:   m.Id,
				SectionType: m.Type,
				TaskId:      taskId,
				Err:         err,
			}
		}

		prs := make([]prrow.Data, 0)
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

	cmds = append(cmds, m.SetIsLoading(true))

	return cmds
}

func (m *Model) ResetRows() {
	m.Prs = nil
	m.allPrs = nil
	m.hiddenCount = 0
	m.unreadCount = 0
	m.autoFetchPages = 0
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
	if !m.showHiddenReviewed {
		visibleTotal := m.TotalCount - m.hiddenCount
		for _, pr := range m.allPrs {
			if pr.IsSyntheticMerged {
				visibleTotal++
			}
		}
		if visibleTotal < len(m.Prs) {
			return len(m.Prs)
		}
		return visibleTotal
	}
	syntheticCount := 0
	for _, pr := range m.allPrs {
		if pr.IsSyntheticMerged {
			syntheticCount++
		}
	}
	return m.TotalCount + syntheticCount
}

func (m Model) GetPagerContent() string {
	pagerContent := ""
	timeElapsed := utils.TimeElapsed(m.LastUpdated())
	if timeElapsed == "now" {
		timeElapsed = "just now"
	} else {
		timeElapsed = fmt.Sprintf("~%v ago", timeElapsed)
	}
	visibleTotal := m.GetTotalCount()
	if visibleTotal > 0 || m.hiddenCount > 0 {
		currItem := 0
		if len(m.Table.Rows) > 0 {
			currItem = m.Table.GetCurrItem() + 1
		}
		pagerContent = fmt.Sprintf(
			"%v Updated %v • %v %v/%v (fetched %v)",
			constants.WaitingIcon,
			timeElapsed,
			m.SingularForm,
			currItem,
			visibleTotal,
			len(m.Table.Rows),
		)
		if m.hiddenCount > 0 {
			if m.showHiddenReviewed {
				pagerContent += fmt.Sprintf(" • showing %d hidden (H to hide)", m.hiddenCount)
			} else {
				pagerContent += fmt.Sprintf(" • %d hidden (H to show)", m.hiddenCount)
			}
		}
	}
	pager := m.Ctx.Styles.ListViewPort.PagerStyle.Render(pagerContent)
	return pager
}

func (m *Model) ConfigGetter() config.SectionConfig {
	return m.cfg.ToSectionConfig()
}
