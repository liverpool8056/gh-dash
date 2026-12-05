package data

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	gh "github.com/cli/go-gh/v2/pkg/api"
	"github.com/stretchr/testify/require"
)

func TestClearEnrichmentCache(t *testing.T) {
	// Save original state
	originalCachedClient := cachedClient
	defer func() {
		cachedClient = originalCachedClient
	}()

	t.Run("clears nil cache without panic", func(t *testing.T) {
		cachedClient = nil
		require.True(t, IsEnrichmentCacheCleared(), "cache should be cleared initially")

		ClearEnrichmentCache()
		require.True(t, IsEnrichmentCacheCleared(), "cache should remain cleared")
	})

	t.Run("clears non-nil cache", func(t *testing.T) {
		// Simulate having a cached client (we use an empty struct pointer
		// since we can't create a real GraphQL client without credentials)
		cachedClient = &gh.GraphQLClient{}
		require.False(
			t,
			IsEnrichmentCacheCleared(),
			"cache should not be cleared when client is set",
		)

		ClearEnrichmentCache()
		require.True(
			t,
			IsEnrichmentCacheCleared(),
			"cache should be cleared after ClearEnrichmentCache",
		)
	})
}

func TestIsEnrichmentCacheCleared(t *testing.T) {
	// Save original state
	originalCachedClient := cachedClient
	defer func() {
		cachedClient = originalCachedClient
	}()

	t.Run("returns true when cache is nil", func(t *testing.T) {
		cachedClient = nil
		require.True(t, IsEnrichmentCacheCleared())
	})

	t.Run("returns false when cache is set", func(t *testing.T) {
		cachedClient = &gh.GraphQLClient{}
		require.False(t, IsEnrichmentCacheCleared())
	})
}

func TestSetClient(t *testing.T) {
	// Save original state
	originalClient := client
	originalCachedClient := cachedClient
	defer func() {
		client = originalClient
		cachedClient = originalCachedClient
	}()

	t.Run("sets both client and cachedClient", func(t *testing.T) {
		client = nil
		cachedClient = nil

		// SetClient with nil should set both to nil
		SetClient(nil)
		require.Nil(t, client)
		require.True(t, IsEnrichmentCacheCleared())
	})
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestFetchPullRequestsAndBasic_QueryAndHelpers(t *testing.T) {
	origClient := client
	origCached := cachedClient
	defer func() {
		client = origClient
		cachedClient = origCached
	}()

	var capturedQueries []string
	mockPRJSON := `{
		"number": 123,
		"title": "feat: integrated notifications",
		"author": {"login": "alice"},
		"authorAssociation": "OWNER",
		"updatedAt": "2026-12-01T10:00:00Z",
		"createdAt": "2026-12-01T08:00:00Z",
		"url": "https://github.com/owner/repo/pull/123",
		"state": "OPEN",
		"repository": {"name": "repo", "nameWithOwner": "owner/repo", "owner": {"login": "owner"}},
		"comments": {"totalCount": 3, "nodes": [{"author": {"login": "bob"}, "updatedAt": "2026-12-01T09:50:00Z"}]},
		"reviewThreads": {"totalCount": 1},
		"reviews": {"totalCount": 2, "nodes": [{"author": {"login": "carol"}, "state": "COMMENTED", "updatedAt": "2026-12-01T09:55:00Z"}]},
		"latestReviews": {"nodes": [
			{"author": {"login": "carol"}, "state": "APPROVED", "updatedAt": "2026-12-01T09:55:00Z", "commit": {"oid": "abc123"}},
			{"author": {"login": "robin"}, "state": "PENDING", "updatedAt": "2026-12-01T09:56:00Z", "commit": {"oid": "abc123"}}
		]},
		"reviewRequests": {"totalCount": 1, "nodes": [{"asCodeOwner": false, "requestedReviewer": {"login": "dave"}}]},
		"timelineItems": {"totalCount": 1, "nodes": [{"createdAt": "2026-12-01T09:59:00Z", "requestedReviewer": {"login": "dave"}}]},
		"commits": {
			"totalCount": 2,
			"nodes": [{
				"commit": {
					"oid": "abc123",
					"committedDate": "2026-12-01T09:00:00Z",
					"statusCheckRollup": {
						"state": "PENDING",
						"contexts": {
							"checkRunCountsByState": [{"count": 2, "state": "FAILURE"}, {"count": 1, "state": "SUCCESS"}],
							"statusContextCountsByState": [{"count": 1, "state": "ERROR"}]
						}
					}
				}
			}]
		}
	}`

	mockClient, err := gh.NewGraphQLClient(gh.ClientOptions{
		Host:      "api.github.com",
		AuthToken: "fake-token",
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rawBody, readErr := io.ReadAll(req.Body)
			require.NoError(t, readErr)
			var payload struct {
				Query string `json:"query"`
			}
			require.NoError(t, json.Unmarshal(rawBody, &payload))
			capturedQueries = append(capturedQueries, payload.Query)

			var respBody string
			if bytes.Contains(rawBody, []byte("FetchPullRequestBasic")) {
				respBody = `{"data":{"resource":` + mockPRJSON + `}}`
			} else {
				respBody = `{"data":{"search":{"nodes":[` + mockPRJSON + `],"issueCount":1,"pageInfo":{"hasNextPage":false,"startCursor":"","endCursor":""}}}}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(respBody)),
			}, nil
		}),
	})
	require.NoError(t, err)
	SetClient(mockClient)

	res, err := FetchPullRequests("is:open", 20, nil)
	require.NoError(t, err)
	require.Len(t, res.Prs, 1)

	basic, err := FetchPullRequestBasic("https://github.com/owner/repo/pull/123")
	require.NoError(t, err)
	require.Equal(t, 123, basic.Number)

	require.Len(t, capturedQueries, 2)
	for _, q := range capturedQueries {
		require.Contains(t, q, "commits(last: 1)")
		require.Contains(t, q, "checkRunCountsByState")
		require.Contains(t, q, "statusContextCountsByState")
		require.Contains(t, q, "comments(last: 1)")
		require.Contains(t, q, "reviews(last: 1)")
		require.Contains(t, q, "latestReviews(last: 20)")
		require.Contains(t, q, "reviewRequests(first: 20)")
		require.Contains(t, q, "timelineItems(last: 1, itemTypes: [REVIEW_REQUESTED_EVENT])")
	}
	require.Contains(t, capturedQueries[0], "search(type: ISSUE_ADVANCED")

	pr := res.Prs[0]
	require.Equal(t, "owner/repo#123", pr.Key())
	require.Equal(t, "abc123", pr.HeadOid())
	require.Equal(t, 2, pr.CommitCount())
	require.Equal(t, "PENDING", pr.CIState())
	require.Equal(t, 3, pr.FailedChecksCount())
	require.Equal(t, "bob", pr.LatestCommentAuthor())
	require.Equal(t, "carol", pr.LatestReviewAuthor())
	require.NotNil(t, pr.MyLatestReview("CAROL"))
	require.Nil(t, pr.MyLatestReview("robin"), "PENDING review must be ignored")
	require.True(t, pr.HasDirectReviewRequest("DAVE"))
	require.False(t, pr.HasDirectReviewRequest("carol"))

	evAt, evUser, evTeam, ok := pr.LatestReviewRequestEvent()
	require.True(t, ok)
	require.Equal(t, time.Date(2026, 12, 1, 9, 59, 0, 0, time.UTC), evAt)
	require.Equal(t, "dave", evUser)
	require.Empty(t, evTeam)
}
