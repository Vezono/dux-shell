package googlecalendar

import "context"

// Provider is the seam a future calendar backend (CalDAV, Microsoft, ...)
// would implement to plug into the same Manager, IPC surface, and QML
// merge logic as Google Calendar. Kept deliberately small: only what the
// IPC surface in handlers.go actually needs.
type Provider interface {
	Name() string

	// ListCalendars returns the calendars visible to acct.
	ListCalendars(ctx context.Context, acct Account) ([]Calendar, error)

	// ListEvents returns events for calID changed since syncToken (empty
	// syncToken means a full sync). A returned nextSyncToken should be
	// passed on the next call for incremental sync; an empty
	// nextSyncToken with a non-nil error wrapping ErrSyncTokenExpired
	// means the caller must retry with an empty syncToken.
	ListEvents(ctx context.Context, acct Account, calID string, syncToken string) (events []Event, nextSyncToken string, err error)

	CreateEvent(ctx context.Context, acct Account, calID string, e Event) (Event, error)
	UpdateEvent(ctx context.Context, acct Account, calID string, e Event) (Event, error)
	DeleteEvent(ctx context.Context, acct Account, calID, eventID string) error
}

// ErrSyncTokenExpired is wrapped by ListEvents when the provider's sync
// token is no longer valid (e.g. Google's 410 Gone) and a full resync of
// the calendar is required.
var ErrSyncTokenExpired = &syncTokenExpiredError{}

type syncTokenExpiredError struct{}

func (*syncTokenExpiredError) Error() string { return "sync token expired, full resync required" }
