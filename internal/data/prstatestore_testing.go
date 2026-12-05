package data

import "time"

// NewPRStateStoreForTesting creates a PRStateStore backed by the given file path.
func NewPRStateStoreForTesting(filePath string) *PRStateStore {
	return &PRStateStore{
		data: prStateFileData{
			MyPRs:      make(map[string]MyPRWatchState),
			Reviews:    make(map[string]ReviewHideState),
			FilterOpen: make(map[string][]TrackedOpenPR),
		},
		filePath: filePath,
		nowFn:    time.Now,
	}
}

// OverridePRStateStoreForTesting replaces the singleton PRStateStore and returns a restore callback.
func OverridePRStateStoreForTesting(store *PRStateStore) func() {
	GetPRStateStore()
	old := prStateStore
	prStateStore = store
	return func() { prStateStore = old }
}
