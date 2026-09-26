package googlecalendar

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestMergeEventDelta_UpsertsAndKeepsUnchanged(t *testing.T) {
	existing := []Event{
		{ID: "a", Title: "Old A"},
		{ID: "b", Title: "B"},
	}
	delta := []Event{
		{ID: "a", Title: "Updated A"},
		{ID: "c", Title: "New C"},
	}

	merged := mergeEventDelta(existing, delta)

	byID := make(map[string]Event, len(merged))
	for _, e := range merged {
		byID[e.ID] = e
	}

	assert.Len(t, merged, 3, "expected b to survive and a/c to be present")
	assert.Equal(t, "Updated A", byID["a"].Title, "delta must overwrite the existing event with the same ID")
	assert.Equal(t, "B", byID["b"].Title, "an event absent from the delta must be kept, not dropped")
	assert.Equal(t, "New C", byID["c"].Title, "a new event in the delta must be added")
}

func TestGeneratePKCEVerifier_MeetsRFCLengthAndIsUnpredictable(t *testing.T) {
	v1 := generatePKCEVerifier()
	v2 := generatePKCEVerifier()

	// RFC 7636 requires a 43-128 char verifier from the unreserved
	// character set; a broken generator (e.g. always returning a fixed
	// string, or using too few random bytes) would fail this.
	assert.GreaterOrEqual(t, len(v1), 43, "verifier shorter than RFC 7636's minimum")
	assert.LessOrEqual(t, len(v1), 128, "verifier longer than RFC 7636's maximum")
	assert.NotEqual(t, v1, v2, "verifier must be freshly random per call, not reused")
}

func TestParseWireTime_AllDayUsesDateOnly(t *testing.T) {
	got, err := parseWireTime("2026-09-19", true)
	assert.NoError(t, err)
	assert.Equal(t, 2026, got.Year())
	assert.Equal(t, time.Month(9), got.Month())
	assert.Equal(t, 19, got.Day())

	_, err = parseWireTime("not-a-date", true)
	assert.Error(t, err, "an invalid all-day date must be rejected, not silently zeroed")
}

func TestParseWireTime_TimedEventRequiresRFC3339(t *testing.T) {
	got, err := parseWireTime("2026-09-19T10:30:00Z", false)
	assert.NoError(t, err)
	assert.Equal(t, 10, got.Hour())

	_, err = parseWireTime("2026-09-19", false)
	assert.Error(t, err, "a bare date must not be accepted for a timed (non-all-day) event")
}

func TestApplyCalendarMeta_StampsNameAndColorOnEveryEvent(t *testing.T) {
	events := []Event{{ID: "e1", Title: "A"}, {ID: "e2", Title: "B"}}
	cal := Calendar{ID: "cal1", Name: "Birthdays", Color: "#33B679"}

	applyCalendarMeta(events, cal)

	for _, e := range events {
		assert.Equal(t, "Birthdays", e.CalendarName, "every event from this calendar must carry its display name")
		assert.Equal(t, "#33B679", e.Color, "every event from this calendar must carry its color")
	}
}

func TestDeriveAccountID_StableAndDistinctPerEmail(t *testing.T) {
	a := deriveAccountID("user@example.com")
	b := deriveAccountID("user@example.com")
	c := deriveAccountID("other@example.com")

	assert.Equal(t, a, b, "the same email must always derive the same account id, so reconnecting doesn't duplicate accounts")
	assert.NotEqual(t, a, c, "different emails must derive different account ids")
}
