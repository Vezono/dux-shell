package googlecalendar

import "time"

// Account is a connected calendar account. It never carries secrets — the
// OAuth refresh token lives only in the freedesktop Secret Service.
type Account struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Email    string `json:"email"`
}

// Calendar is a single calendar belonging to an Account.
type Calendar struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Writable bool   `json:"writable"`
	Primary  bool   `json:"primary"`
}

// Event is a provider-agnostic calendar event. CalendarName and Color are
// filled in from the owning Calendar at sync time (see Manager.syncAccount)
// so QML can render each calendar's events in its own color without a
// separate lookup.
type Event struct {
	ID           string    `json:"id"`
	CalendarID   string    `json:"calendarId"`
	CalendarName string    `json:"calendarName,omitempty"`
	Title        string    `json:"title"`
	Location     string    `json:"location,omitempty"`
	Description  string    `json:"description,omitempty"`
	URL          string    `json:"url,omitempty"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	AllDay       bool      `json:"allDay"`
	Color        string    `json:"color,omitempty"`
	ReadOnly     bool      `json:"readOnly"`
}

// Update is broadcast to subscribers whenever accounts or their events change.
type Update struct {
	Accounts []Account                          `json:"accounts"`
	Events   map[string]map[string][]Event      `json:"events"` // accountID -> calendarID -> events
	Errors   map[string]string                  `json:"errors,omitempty"` // accountID -> last sync error
}
