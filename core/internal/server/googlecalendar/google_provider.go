package googlecalendar

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const googleCalendarAPIBase = "https://www.googleapis.com/calendar/v3"

// ClientForAccount returns an authenticated *http.Client for acct. Supplied
// by the Manager, which owns token storage/refresh — keeps this provider
// free of any knowledge of how credentials are obtained.
type ClientForAccount func(ctx context.Context, acct Account) (*http.Client, error)

type googleProvider struct {
	clientFor ClientForAccount
	apiBase   string // overridable in tests; defaults to googleCalendarAPIBase
}

// NewGoogleProvider constructs the Google Calendar REST API v3 provider.
// Hand-rolled REST calls rather than the generated google.golang.org/api
// client: the surface used here is a handful of stable endpoints, and the
// generated client pulls in a large dependency tree for little benefit here.
func NewGoogleProvider(clientFor ClientForAccount) Provider {
	return &googleProvider{clientFor: clientFor, apiBase: googleCalendarAPIBase}
}

func (p *googleProvider) Name() string { return "google" }

type gCalendarListEntry struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	BackgroundColor string `json:"backgroundColor"`
	Primary         bool   `json:"primary"`
	AccessRole      string `json:"accessRole"`
}

type gCalendarList struct {
	Items []gCalendarListEntry `json:"items"`
}

func (p *googleProvider) ListCalendars(ctx context.Context, acct Account) ([]Calendar, error) {
	var page gCalendarList
	if err := p.get(ctx, acct, p.apiBase+"/users/me/calendarList", &page); err != nil {
		return nil, err
	}

	calendars := make([]Calendar, 0, len(page.Items))
	for _, item := range page.Items {
		calendars = append(calendars, Calendar{
			ID:       item.ID,
			Name:     item.Summary,
			Color:    item.BackgroundColor,
			Primary:  item.Primary,
			Writable: item.AccessRole == "owner" || item.AccessRole == "writer",
		})
	}
	return calendars, nil
}

type gEventDateTime struct {
	Date     string `json:"date,omitempty"`     // all-day events
	DateTime string `json:"dateTime,omitempty"` // timed events
}

type gEvent struct {
	ID          string         `json:"id,omitempty"`
	Status      string         `json:"status,omitempty"`
	Summary     string         `json:"summary"`
	Location    string         `json:"location,omitempty"`
	Description string         `json:"description,omitempty"`
	HTMLLink    string         `json:"htmlLink,omitempty"`
	ColorID     string         `json:"colorId,omitempty"`
	Start       gEventDateTime `json:"start"`
	End         gEventDateTime `json:"end"`
}

type gEventsPage struct {
	Items         []gEvent `json:"items"`
	NextPageToken string   `json:"nextPageToken,omitempty"`
	NextSyncToken string   `json:"nextSyncToken,omitempty"`
}

func (p *googleProvider) ListEvents(ctx context.Context, acct Account, calID string, syncToken string) ([]Event, string, error) {
	base := fmt.Sprintf("%s/calendars/%s/events", p.apiBase, url.PathEscape(calID))
	values := url.Values{"singleEvents": {"true"}, "maxResults": {"250"}}
	if syncToken != "" {
		values.Set("syncToken", syncToken)
	} else {
		// Full sync: bound to a sane window instead of importing a user's
		// entire calendar history.
		values.Set("timeMin", time.Now().AddDate(-1, 0, 0).Format(time.RFC3339))
		values.Set("timeMax", time.Now().AddDate(1, 0, 0).Format(time.RFC3339))
	}

	var events []Event
	nextSyncToken := ""
	pageToken := ""
	for {
		if pageToken != "" {
			values.Set("pageToken", pageToken)
		}

		var page gEventsPage
		status, err := p.getStatus(ctx, acct, base+"?"+values.Encode(), &page)
		if err != nil {
			if status == http.StatusGone {
				return nil, "", fmt.Errorf("%w: %v", ErrSyncTokenExpired, err)
			}
			return nil, "", err
		}

		for _, ge := range page.Items {
			if ge.Status == "cancelled" {
				continue
			}
			events = append(events, convertGoogleEvent(calID, ge))
		}

		if page.NextSyncToken != "" {
			nextSyncToken = page.NextSyncToken
		}
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}

	return events, nextSyncToken, nil
}

func convertGoogleEvent(calID string, ge gEvent) Event {
	allDay := ge.Start.Date != ""
	start, end := parseGoogleTime(ge.Start), parseGoogleTime(ge.End)
	return Event{
		ID:          ge.ID,
		CalendarID:  calID,
		Title:       ge.Summary,
		Location:    ge.Location,
		Description: ge.Description,
		URL:         ge.HTMLLink,
		Start:       start,
		End:         end,
		AllDay:      allDay,
	}
}

func parseGoogleTime(dt gEventDateTime) time.Time {
	if dt.DateTime != "" {
		if t, err := time.Parse(time.RFC3339, dt.DateTime); err == nil {
			return t
		}
	}
	if dt.Date != "" {
		if t, err := time.Parse("2006-01-02", dt.Date); err == nil {
			return t
		}
	}
	return time.Time{}
}

func eventToGoogle(e Event) gEvent {
	ge := gEvent{
		ID:          e.ID,
		Summary:     e.Title,
		Location:    e.Location,
		Description: e.Description,
	}
	if e.AllDay {
		ge.Start = gEventDateTime{Date: e.Start.Format("2006-01-02")}
		ge.End = gEventDateTime{Date: e.End.Format("2006-01-02")}
	} else {
		ge.Start = gEventDateTime{DateTime: e.Start.Format(time.RFC3339)}
		ge.End = gEventDateTime{DateTime: e.End.Format(time.RFC3339)}
	}
	return ge
}

func (p *googleProvider) CreateEvent(ctx context.Context, acct Account, calID string, e Event) (Event, error) {
	var created gEvent
	url := fmt.Sprintf("%s/calendars/%s/events", p.apiBase, url.PathEscape(calID))
	if err := p.send(ctx, acct, http.MethodPost, url, eventToGoogle(e), &created); err != nil {
		return Event{}, err
	}
	return convertGoogleEvent(calID, created), nil
}

func (p *googleProvider) UpdateEvent(ctx context.Context, acct Account, calID string, e Event) (Event, error) {
	var updated gEvent
	url := fmt.Sprintf("%s/calendars/%s/events/%s", p.apiBase, url.PathEscape(calID), url.PathEscape(e.ID))
	if err := p.send(ctx, acct, http.MethodPut, url, eventToGoogle(e), &updated); err != nil {
		return Event{}, err
	}
	return convertGoogleEvent(calID, updated), nil
}

func (p *googleProvider) DeleteEvent(ctx context.Context, acct Account, calID, eventID string) error {
	url := fmt.Sprintf("%s/calendars/%s/events/%s", p.apiBase, url.PathEscape(calID), url.PathEscape(eventID))
	return p.send(ctx, acct, http.MethodDelete, url, nil, nil)
}

func (p *googleProvider) get(ctx context.Context, acct Account, u string, out any) error {
	_, err := p.getStatus(ctx, acct, u, out)
	return err
}

func (p *googleProvider) getStatus(ctx context.Context, acct Account, u string, out any) (int, error) {
	return p.doStatus(ctx, acct, http.MethodGet, u, nil, out)
}

func (p *googleProvider) send(ctx context.Context, acct Account, method, u string, body any, out any) error {
	_, err := p.doStatus(ctx, acct, method, u, body, out)
	return err
}

func (p *googleProvider) doStatus(ctx context.Context, acct Account, method, u string, body any, out any) (int, error) {
	client, err := p.clientFor(ctx, acct)
	if err != nil {
		return 0, fmt.Errorf("no authenticated client for account: %w", err)
	}

	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reqBody = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, reqBody)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, fmt.Errorf("google calendar api %s %s: %d: %s", method, u, resp.StatusCode, string(data))
	}

	if out == nil || resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
}
