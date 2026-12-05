package data

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/log/v2"
)

const prStatePruneAge = 90 * 24 * time.Hour

// PRAlert summarizes unread activity or resurfaced status for a PR row.
type PRAlert struct {
	NewComments      int    `json:"newComments,omitempty"`
	CIState          string `json:"ciState,omitempty"`
	FailedChecks     int    `json:"failedChecks,omitempty"`
	Merged           bool   `json:"merged,omitempty"`
	ResurfacedReason string `json:"resurfacedReason,omitempty"`
}

// HasAlert reports whether any notification badge or dot should be shown.
func (a PRAlert) HasAlert() bool {
	return a.NewComments > 0 || a.CIState != "" || a.Merged || a.ResurfacedReason != ""
}

// MyPRWatchState stores last-seen baselines and unread alerts for an authored PR.
type MyPRWatchState struct {
	Key                   string           `json:"key"`
	URL                   string           `json:"url"`
	Repo                  string           `json:"repo"`
	Number                int              `json:"number"`
	SeenState             string           `json:"seenState"`
	SeenCommentCount      int              `json:"seenCommentCount"`
	SeenReviewCount       int              `json:"seenReviewCount"`
	SeenReviewThreadCount int              `json:"seenReviewThreadCount"`
	SeenCIState           string           `json:"seenCiState"`
	SeenFailedChecks      int              `json:"seenFailedChecks"`
	SeenHeadOid           string           `json:"seenHeadOid"`
	SeenAt                time.Time        `json:"seenAt"`
	UnreadCommentsDelta   int              `json:"unreadCommentsDelta,omitempty"`
	UnreadCIState         string           `json:"unreadCiState,omitempty"`
	UnreadFailedChecks    int              `json:"unreadFailedChecks,omitempty"`
	UnreadMerged          bool             `json:"unreadMerged,omitempty"`
	MergedPR              *PullRequestData `json:"mergedPr,omitempty"`
	FilterKeys            []string         `json:"filterKeys,omitempty"`
	UpdatedAt             time.Time        `json:"updatedAt"`
}

// ReviewHideState stores manual/auto hide state and resurface tracking for others' PRs.
type ReviewHideState struct {
	Mode                  string    `json:"mode,omitempty"` // "hidden", "shown", or ""
	HeadOid               string    `json:"headOid,omitempty"`
	CommitCount           int       `json:"commitCount,omitempty"`
	DirectReviewRequested bool      `json:"directReviewRequested,omitempty"`
	LatestReviewRequestAt time.Time `json:"latestReviewRequestAt,omitempty"`
	HiddenAt              time.Time `json:"hiddenAt,omitempty"`
	ResurfacedReason      string    `json:"resurfacedReason,omitempty"` // "new_commits", "review_requested", or ""
	ResurfacedAt          time.Time `json:"resurfacedAt,omitempty"`
	UpdatedAt             time.Time `json:"updatedAt"`
}

// TrackedOpenPR identifies an open authored PR previously observed for a section filter.
type TrackedOpenPR struct {
	Key    string `json:"key"`
	URL    string `json:"url"`
	Number int    `json:"number"`
}

type prStateFileData struct {
	MyPRs      map[string]MyPRWatchState   `json:"myPrs"`
	Reviews    map[string]ReviewHideState  `json:"reviews"`
	FilterOpen map[string][]TrackedOpenPR  `json:"filterOpen"`
}

// PRStateStore persists My-PR notification baselines/alerts and reviewed-PR hiding state.
type PRStateStore struct {
	mu       sync.RWMutex
	saveMu   sync.Mutex
	saveWg   sync.WaitGroup
	data     prStateFileData
	filePath string
	nowFn    func() time.Time
}

func newPRStateStore(filename string) *PRStateStore {
	store := &PRStateStore{
		data: prStateFileData{
			MyPRs:      make(map[string]MyPRWatchState),
			Reviews:    make(map[string]ReviewHideState),
			FilterOpen: make(map[string][]TrackedOpenPR),
		},
		nowFn: time.Now,
	}
	filePath, err := getStateFilePath(filename)
	if err != nil {
		log.Error("Failed to get state file path for PR state", "err", err)
	}
	store.filePath = filePath
	if err := store.load(); err != nil {
		log.Error("Failed to load PR state store", "err", err)
	}
	return store
}

func (s *PRStateStore) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *PRStateStore) ensureMapsLocked() {
	if s.data.MyPRs == nil {
		s.data.MyPRs = make(map[string]MyPRWatchState)
	}
	if s.data.Reviews == nil {
		s.data.Reviews = make(map[string]ReviewHideState)
	}
	if s.data.FilterOpen == nil {
		s.data.FilterOpen = make(map[string][]TrackedOpenPR)
	}
}

func (s *PRStateStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureMapsLocked()

	if s.filePath == "" {
		return nil
	}

	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var parsed prStateFileData
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	s.data = parsed
	s.ensureMapsLocked()
	s.pruneLocked()
	return nil
}

func (s *PRStateStore) pruneLocked() {
	cutoff := s.now().Add(-prStatePruneAge)
	for k, st := range s.data.MyPRs {
		if st.UpdatedAt.IsZero() || st.UpdatedAt.Before(cutoff) {
			delete(s.data.MyPRs, k)
		}
	}
	for k, st := range s.data.Reviews {
		if st.UpdatedAt.IsZero() || st.UpdatedAt.Before(cutoff) {
			delete(s.data.Reviews, k)
		}
	}
}

func (s *PRStateStore) save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.RLock()
	if s.filePath == "" {
		s.mu.RUnlock()
		return nil
	}
	raw, err := json.Marshal(s.data)
	filePath := s.filePath
	s.mu.RUnlock()
	if err != nil {
		return err
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, ".tmp-pr-state-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(raw); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

// Flush waits for any pending background saves and writes the current store state synchronously.
func (s *PRStateStore) Flush() error {
	s.saveWg.Wait()
	return s.save()
}

func (s *PRStateStore) triggerSave() {
	s.saveWg.Add(1)
	go func() {
		defer s.saveWg.Done()
		_ = s.save()
	}()
}

// ReconcileMyPR compares an authored PR against its saved baseline and updates unread alerts.
func (s *PRStateStore) ReconcileMyPR(pr PullRequestData, currentUser string) PRAlert {
	key := pr.Key()
	if key == "#0" || pr.Number == 0 {
		return PRAlert{}
	}

	now := s.now()
	currOid := pr.HeadOid()
	currCI := pr.CIState()
	currFailed := pr.FailedChecksCount()

	s.mu.Lock()
	s.ensureMapsLocked()

	st, exists := s.data.MyPRs[key]
	if !exists {
		s.data.MyPRs[key] = MyPRWatchState{
			Key:                   key,
			URL:                   pr.Url,
			Repo:                  pr.Repository.NameWithOwner,
			Number:                pr.Number,
			SeenState:             pr.State,
			SeenCommentCount:      pr.Comments.TotalCount,
			SeenReviewCount:       pr.Reviews.TotalCount,
			SeenReviewThreadCount: pr.ReviewThreads.TotalCount,
			SeenCIState:           currCI,
			SeenFailedChecks:      currFailed,
			SeenHeadOid:           currOid,
			SeenAt:                now,
			UpdatedAt:             now,
		}
		s.mu.Unlock()
		s.triggerSave()
		return PRAlert{}
	}

	mutated := false
	if pr.Url != "" && st.URL != pr.Url {
		st.URL = pr.Url
		mutated = true
	}

	// 1. New comments / reviews / review threads (with self-suppression).
	commentDiff := pr.Comments.TotalCount - st.SeenCommentCount
	reviewDiff := pr.Reviews.TotalCount - st.SeenReviewCount
	threadDiff := pr.ReviewThreads.TotalCount - st.SeenReviewThreadCount

	switch {
	case commentDiff > 0 && reviewDiff <= 0 && threadDiff <= 0 &&
		currentUser != "" && strings.EqualFold(pr.LatestCommentAuthor(), currentUser):
		st.SeenCommentCount = pr.Comments.TotalCount
		mutated = true
	case reviewDiff > 0 && commentDiff <= 0 && threadDiff <= 0 &&
		currentUser != "" && strings.EqualFold(pr.LatestReviewAuthor(), currentUser):
		st.SeenReviewCount = pr.Reviews.TotalCount
		mutated = true
	case threadDiff > 0 && commentDiff <= 0 && reviewDiff <= 0 &&
		currentUser != "" && strings.EqualFold(pr.LatestReviewAuthor(), currentUser):
		st.SeenReviewThreadCount = pr.ReviewThreads.TotalCount
		mutated = true
	case commentDiff > 0 || reviewDiff > 0 || threadDiff > 0:
		delta := max(0, commentDiff) + max(0, reviewDiff)
		if delta == 0 && threadDiff > 0 {
			delta = threadDiff
		}
		if delta > st.UnreadCommentsDelta {
			st.UnreadCommentsDelta = delta
			mutated = true
		}
	}

	// 2. CI status updates (reset on new commit; alert on any failing job or terminal state change).
	if currOid != "" && st.SeenHeadOid != "" && currOid != st.SeenHeadOid {
		st.SeenHeadOid = currOid
		st.SeenCIState = ""
		st.SeenFailedChecks = 0
		st.UnreadCIState = ""
		st.UnreadFailedChecks = 0
		mutated = true
	} else if st.SeenHeadOid == "" && currOid != "" {
		st.SeenHeadOid = currOid
		mutated = true
	}

	switch {
	case currFailed > st.SeenFailedChecks && currFailed > st.UnreadFailedChecks:
		st.UnreadCIState = "FAILURE"
		st.UnreadFailedChecks = currFailed
		mutated = true
	case isTerminalCIState(currCI):
		if currCI != st.SeenCIState && st.UnreadCIState != currCI {
			st.UnreadCIState = currCI
			st.UnreadFailedChecks = currFailed
			mutated = true
		}
	case isPendingCIState(currCI) && (isTerminalCIState(st.SeenCIState) || currFailed < st.SeenFailedChecks):
		// Re-run started on the same commit; lower seen state/failures so completion or a new failure alerts.
		st.SeenCIState = currCI
		if currFailed < st.SeenFailedChecks {
			st.SeenFailedChecks = currFailed
		}
		mutated = true
	}

	// 3. Merged transition (or silent close).
	if st.SeenState == "OPEN" && pr.State == "MERGED" {
		if !st.UnreadMerged {
			st.UnreadMerged = true
			prCopy := pr
			st.MergedPR = &prCopy
			mutated = true
		}
	} else if st.SeenState == "OPEN" && pr.State == "CLOSED" {
		st.SeenState = "CLOSED"
		mutated = true
	}

	if mutated {
		st.UpdatedAt = now
		s.data.MyPRs[key] = st
	}
	alert := PRAlert{
		NewComments:  st.UnreadCommentsDelta,
		CIState:      st.UnreadCIState,
		FailedChecks: st.UnreadFailedChecks,
		Merged:       st.UnreadMerged,
	}
	s.mu.Unlock()

	if mutated {
		s.triggerSave()
	}
	return alert
}

func isTerminalCIState(state string) bool {
	return state == "SUCCESS" || state == "FAILURE" || state == "ERROR"
}

func isPendingCIState(state string) bool {
	return state == "PENDING" || state == "EXPECTED"
}

// DiffAndUpdateFilterOpen compares currently fetched open authored PRs against the previous
// snapshot for filterKey and returns vanished PRs that should be checked for merge/close.
func (s *PRStateStore) DiffAndUpdateFilterOpen(
	filterKey string,
	openAuthored []PullRequestData,
) []TrackedOpenPR {
	if filterKey == "" {
		return nil
	}

	curr := make([]TrackedOpenPR, 0, len(openAuthored))
	currSet := make(map[string]bool, len(openAuthored))
	for _, pr := range openAuthored {
		if pr.State != "OPEN" || pr.Number == 0 {
			continue
		}
		k := pr.Key()
		currSet[k] = true
		curr = append(curr, TrackedOpenPR{
			Key:    k,
			URL:    pr.Url,
			Number: pr.Number,
		})
	}

	s.mu.Lock()
	s.ensureMapsLocked()
	prev := s.data.FilterOpen[filterKey]
	var vanished []TrackedOpenPR
	for _, tracked := range prev {
		if currSet[tracked.Key] || tracked.URL == "" {
			continue
		}
		if st, ok := s.data.MyPRs[tracked.Key]; ok {
			if st.SeenState == "MERGED" || st.SeenState == "CLOSED" || st.UnreadMerged {
				continue
			}
		}
		vanished = append(vanished, tracked)
		if len(vanished) >= 5 {
			break
		}
	}
	s.data.FilterOpen[filterKey] = curr
	s.mu.Unlock()

	s.triggerSave()
	return vanished
}

// RecordVanishedMergedPR stores an unacknowledged merged snapshot for an authored PR that
// disappeared from a filter (e.g. an is:open My PRs tab).
func (s *PRStateStore) RecordVanishedMergedPR(pr PullRequestData, filterKey string) bool {
	key := pr.Key()
	if key == "#0" || pr.Number == 0 {
		return false
	}

	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()

	st := s.data.MyPRs[key]
	if st.SeenState == "MERGED" && !st.UnreadMerged {
		s.mu.Unlock()
		return false
	}

	st.Key = key
	st.URL = pr.Url
	st.Repo = pr.Repository.NameWithOwner
	st.Number = pr.Number
	if st.SeenState == "" {
		st.SeenState = "OPEN"
	}
	st.UnreadMerged = true
	prCopy := pr
	st.MergedPR = &prCopy
	if filterKey != "" && !slices.Contains(st.FilterKeys, filterKey) {
		st.FilterKeys = append(st.FilterKeys, filterKey)
	}
	st.UpdatedAt = now
	s.data.MyPRs[key] = st
	s.mu.Unlock()

	s.triggerSave()
	return true
}

// MarkVanishedClosedPR records that a vanished PR was closed (unmerged) so it isn't re-checked.
func (s *PRStateStore) MarkVanishedClosedPR(key string) {
	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()
	if st, ok := s.data.MyPRs[key]; ok {
		st.SeenState = "CLOSED"
		st.UnreadMerged = false
		st.MergedPR = nil
		st.FilterKeys = nil
		st.UpdatedAt = now
		s.data.MyPRs[key] = st
	}
	s.mu.Unlock()
	s.triggerSave()
}

// UnacknowledgedMergedPRsForFilter returns cached merged PRs that still need notification for filterKey.
func (s *PRStateStore) UnacknowledgedMergedPRsForFilter(filterKey string) []PullRequestData {
	if filterKey == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var res []PullRequestData
	for _, st := range s.data.MyPRs {
		if !st.UnreadMerged || st.MergedPR == nil {
			continue
		}
		if slices.Contains(st.FilterKeys, filterKey) {
			res = append(res, *st.MergedPR)
		}
	}
	return res
}

// AcknowledgeMyPR advances the seen baseline to pr and clears all unread My-PR alerts.
func (s *PRStateStore) AcknowledgeMyPR(pr PullRequestData) {
	key := pr.Key()
	if key == "#0" || pr.Number == 0 {
		return
	}

	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()
	s.data.MyPRs[key] = MyPRWatchState{
		Key:                   key,
		URL:                   pr.Url,
		Repo:                  pr.Repository.NameWithOwner,
		Number:                pr.Number,
		SeenState:             pr.State,
		SeenCommentCount:      pr.Comments.TotalCount,
		SeenReviewCount:       pr.Reviews.TotalCount,
		SeenReviewThreadCount: pr.ReviewThreads.TotalCount,
		SeenCIState:           pr.CIState(),
		SeenFailedChecks:      pr.FailedChecksCount(),
		SeenHeadOid:           pr.HeadOid(),
		SeenAt:                now,
		UpdatedAt:             now,
	}
	s.mu.Unlock()

	s.triggerSave()
}

// BumpSelfComment increments the baseline comment count after the user posts a comment from gh-dash.
func (s *PRStateStore) BumpSelfComment(key string) {
	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()
	if st, ok := s.data.MyPRs[key]; ok {
		st.SeenCommentCount++
		st.UpdatedAt = now
		s.data.MyPRs[key] = st
		s.mu.Unlock()
		s.triggerSave()
		return
	}
	s.mu.Unlock()
}

// MarkSelfMerged marks an authored PR as already acknowledged when merged via gh-dash.
func (s *PRStateStore) MarkSelfMerged(key string) {
	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()
	if st, ok := s.data.MyPRs[key]; ok {
		st.SeenState = "MERGED"
		st.UnreadMerged = false
		st.MergedPR = nil
		st.FilterKeys = nil
		st.UpdatedAt = now
		s.data.MyPRs[key] = st
		s.mu.Unlock()
		s.triggerSave()
		return
	}
	s.mu.Unlock()
}

// ReconcileOtherPR determines whether someone else's PR should be hidden as reviewed,
// or whether a previously hidden PR has resurfaced due to new commits or review requests.
func (s *PRStateStore) ReconcileOtherPR(
	pr PullRequestData,
	currentUser string,
	isReviewRequestedSection bool,
) (isHidden bool, resurfacedReason string) {
	key := pr.Key()
	if key == "#0" || pr.Number == 0 {
		return false, ""
	}

	now := s.now()
	currOid := pr.HeadOid()
	currCommitCount := pr.CommitCount()
	currDirectReq := pr.HasDirectReviewRequest(currentUser)
	evAt, evUser, evTeam, hasEv := pr.LatestReviewRequestEvent()

	s.mu.Lock()
	s.ensureMapsLocked()
	st, exists := s.data.Reviews[key]

	if exists && st.Mode == "shown" {
		s.mu.Unlock()
		return false, ""
	}

	if exists && st.Mode == "hidden" {
		// 1. New commits pushed or force-pushed.
		if (currOid != "" && st.HeadOid != "" && currOid != st.HeadOid) ||
			(st.CommitCount > 0 && currCommitCount > st.CommitCount) {
			st.Mode = ""
			st.ResurfacedReason = "new_commits"
			st.ResurfacedAt = now
			st.UpdatedAt = now
			s.data.Reviews[key] = st
			s.mu.Unlock()
			s.triggerSave()
			return false, "new_commits"
		}

		// 2. Direct review request appeared when it wasn't requested at hide time.
		if currDirectReq && !st.DirectReviewRequested {
			st.Mode = ""
			st.ResurfacedReason = "review_requested"
			st.ResurfacedAt = now
			st.UpdatedAt = now
			s.data.Reviews[key] = st
			s.mu.Unlock()
			s.triggerSave()
			return false, "review_requested"
		}

		// Silently clear stale DirectReviewRequested if request disappeared after hiding.
		mutated := false
		if !currDirectReq && st.DirectReviewRequested {
			st.DirectReviewRequested = false
			st.UpdatedAt = now
			mutated = true
		}

		// 3. New ReviewRequestedEvent (catches re-requests and team requests).
		if hasEv && evAt.After(st.LatestReviewRequestAt) && evAt.After(st.HiddenAt) {
			if (currentUser != "" && strings.EqualFold(evUser, currentUser)) ||
				(evTeam != "" && isReviewRequestedSection) {
				st.Mode = ""
				st.ResurfacedReason = "review_requested"
				st.ResurfacedAt = now
				st.UpdatedAt = now
				s.data.Reviews[key] = st
				s.mu.Unlock()
				s.triggerSave()
				return false, "review_requested"
			}
		}

		if mutated {
			s.data.Reviews[key] = st
			s.mu.Unlock()
			s.triggerSave()
			return true, ""
		}

		s.mu.Unlock()
		return true, ""
	}

	// Not manually hidden or shown: check automatic GitHub review detection.
	myRev := pr.MyLatestReview(currentUser)
	if myRev != nil && !currDirectReq {
		sameCommit := (myRev.Commit.Oid != "" && currOid != "" && myRev.Commit.Oid == currOid) ||
			(myRev.Commit.Oid == "" && !pr.HeadCommittedAt().After(myRev.UpdatedAt))
		if sameCommit {
			canAutoHide := true
			if exists && !st.ResurfacedAt.IsZero() && !myRev.UpdatedAt.After(st.ResurfacedAt) {
				canAutoHide = false
			}
			if canAutoHide {
				latestReqAt := evAt
				s.data.Reviews[key] = ReviewHideState{
					Mode:                  "hidden",
					HeadOid:               currOid,
					CommitCount:           currCommitCount,
					DirectReviewRequested: false,
					LatestReviewRequestAt: latestReqAt,
					HiddenAt:              now,
					ResurfacedReason:      "",
					UpdatedAt:             now,
				}
				s.mu.Unlock()
				s.triggerSave()
				return true, ""
			}
		}
	}

	reason := ""
	if exists {
		reason = st.ResurfacedReason
	}
	s.mu.Unlock()
	return false, reason
}

// HideReviewedPR explicitly hides a reviewed PR and snapshots its current head and review-request state.
func (s *PRStateStore) HideReviewedPR(pr PullRequestData, currentUser string) {
	key := pr.Key()
	if key == "#0" || pr.Number == 0 {
		return
	}

	now := s.now()
	latestReqAt, _, _, hasEv := pr.LatestReviewRequestEvent()
	if !hasEv {
		latestReqAt = time.Time{}
	}

	s.mu.Lock()
	s.ensureMapsLocked()
	s.data.Reviews[key] = ReviewHideState{
		Mode:                  "hidden",
		HeadOid:               pr.HeadOid(),
		CommitCount:           pr.CommitCount(),
		DirectReviewRequested: pr.HasDirectReviewRequest(currentUser),
		LatestReviewRequestAt: latestReqAt,
		HiddenAt:              now,
		ResurfacedReason:      "",
		UpdatedAt:             now,
	}
	s.mu.Unlock()

	s.triggerSave()
}

// UnhideReviewedPR explicitly marks a PR as shown so automatic review hiding does not re-hide it.
func (s *PRStateStore) UnhideReviewedPR(key string) {
	if key == "" || key == "#0" {
		return
	}

	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()
	st := s.data.Reviews[key]
	st.Mode = "shown"
	st.ResurfacedReason = ""
	st.UpdatedAt = now
	s.data.Reviews[key] = st
	s.mu.Unlock()

	s.triggerSave()
}

// ClearResurfacedReason dismisses the resurfaced badge on a PR without hiding it.
func (s *PRStateStore) ClearResurfacedReason(key string) {
	if key == "" || key == "#0" {
		return
	}

	now := s.now()
	s.mu.Lock()
	s.ensureMapsLocked()
	if st, ok := s.data.Reviews[key]; ok && st.ResurfacedReason != "" {
		st.ResurfacedReason = ""
		st.UpdatedAt = now
		s.data.Reviews[key] = st
		s.mu.Unlock()
		s.triggerSave()
		return
	}
	s.mu.Unlock()
}

var (
	prStateStore     *PRStateStore
	prStateStoreOnce sync.Once
)

// GetPRStateStore returns the singleton PRStateStore backed by ~/.local/state/gh-dash/pr-state.json.
func GetPRStateStore() *PRStateStore {
	prStateStoreOnce.Do(func() {
		prStateStore = newPRStateStore("pr-state.json")
	})
	return prStateStore
}
