package googlecalendar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGoogleProvider stands in for the real Google Calendar API so
// sync-token handling can be tested without network access or real
// credentials.
func fakeGoogleProvider(t *testing.T, handler http.HandlerFunc) *googleProvider {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	clientFor := func(_ context.Context, _ Account) (*http.Client, error) {
		return srv.Client(), nil
	}
	return &googleProvider{clientFor: clientFor, apiBase: srv.URL}
}

func TestListEvents_SyncTokenExpired_WrapsErrSyncTokenExpired(t *testing.T) {
	p := fakeGoogleProvider(t, func(w http.ResponseWriter, r *http.Request) {
		// Google returns 410 Gone when a stored syncToken is no longer valid.
		w.WriteHeader(http.StatusGone)
		w.Write([]byte(`{"error":{"code":410,"message":"Sync token is no longer valid"}}`))
	})

	_, _, err := p.ListEvents(context.Background(), Account{ID: "acct"}, "cal1", "stale-token")

	require.Error(t, err, "a 410 response must surface as an error")
	assert.ErrorIs(t, err, ErrSyncTokenExpired, "a 410 must be reported as a sync-token expiry, not a generic error, so callers know to full-resync")
}

func TestListEvents_FullSync_ReturnsEventsAndNewSyncToken(t *testing.T) {
	p := fakeGoogleProvider(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.URL.Query().Get("syncToken"), "a full sync request must not carry a syncToken")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(gEventsPage{
			Items:         []gEvent{{ID: "e1", Summary: "Full sync event"}},
			NextSyncToken: "fresh-token",
		})
	})

	events, nextToken, err := p.ListEvents(context.Background(), Account{ID: "acct"}, "cal1", "")

	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, "Full sync event", events[0].Title)
	assert.Equal(t, "fresh-token", nextToken)
}

func TestListEvents_SkipsCancelledEvents(t *testing.T) {
	p := fakeGoogleProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(gEventsPage{
			Items: []gEvent{
				{ID: "e1", Summary: "Kept"},
				{ID: "e2", Summary: "Cancelled", Status: "cancelled"},
			},
		})
	})

	events, _, err := p.ListEvents(context.Background(), Account{ID: "acct"}, "cal1", "")

	require.NoError(t, err)
	require.Len(t, events, 1, "a cancelled event must be filtered out, not surfaced to the UI")
	assert.Equal(t, "e1", events[0].ID)
}

func TestListEvents_FollowsPagination(t *testing.T) {
	calls := 0
	p := fakeGoogleProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("pageToken") == "" {
			json.NewEncoder(w).Encode(gEventsPage{
				Items:         []gEvent{{ID: "e1", Summary: "Page 1"}},
				NextPageToken: "page2",
			})
			return
		}
		json.NewEncoder(w).Encode(gEventsPage{
			Items:         []gEvent{{ID: "e2", Summary: "Page 2"}},
			NextSyncToken: "final-token",
		})
	})

	events, nextToken, err := p.ListEvents(context.Background(), Account{ID: "acct"}, "cal1", "")

	require.NoError(t, err)
	assert.Equal(t, 2, calls, "a NextPageToken must trigger a follow-up request")
	require.Len(t, events, 2)
	assert.Equal(t, "final-token", nextToken)
}

func TestCreateEvent_SendsAllDayAsDateOnly(t *testing.T) {
	var captured gEvent
	p := fakeGoogleProvider(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		captured.ID = "created-id"
		json.NewEncoder(w).Encode(captured)
	})

	e := Event{Title: "Birthday", AllDay: true}
	e.Start, _ = parseWireTime("2026-09-19", true)
	e.End, _ = parseWireTime("2026-09-20", true)

	created, err := p.CreateEvent(context.Background(), Account{ID: "acct"}, "cal1", e)

	require.NoError(t, err)
	assert.Equal(t, "2026-09-19", captured.Start.Date, "an all-day event must be sent with a date, not a dateTime")
	assert.Empty(t, captured.Start.DateTime)
	assert.Equal(t, "created-id", created.ID)
}
