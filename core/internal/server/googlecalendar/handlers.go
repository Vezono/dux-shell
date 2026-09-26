package googlecalendar

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/AvengeMedia/DankMaterialShell/core/internal/server/models"
	"github.com/AvengeMedia/dankgo/ipc"
)

// HandleRequest routes an IPC request under the "googlecalendar." prefix.
func HandleRequest(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	switch req.Method {
	case "googlecalendar.listAccounts":
		handleListAccounts(conn, req, manager)
	case "googlecalendar.setOAuthClient":
		handleSetOAuthClient(conn, req, manager)
	case "googlecalendar.startAuth":
		handleStartAuth(conn, req, manager)
	case "googlecalendar.cancelAuth":
		handleCancelAuth(conn, req, manager)
	case "googlecalendar.removeAccount":
		handleRemoveAccount(conn, req, manager)
	case "googlecalendar.listCalendars":
		handleListCalendars(conn, req, manager)
	case "googlecalendar.listEvents":
		handleListEvents(conn, req, manager)
	case "googlecalendar.createEvent":
		handleCreateEvent(conn, req, manager)
	case "googlecalendar.updateEvent":
		handleUpdateEvent(conn, req, manager)
	case "googlecalendar.deleteEvent":
		handleDeleteEvent(conn, req, manager)
	case "googlecalendar.refresh":
		handleRefresh(conn, req, manager)
	default:
		models.RespondError(conn, req.ID, fmt.Sprintf("unknown method: %s", req.Method))
	}
}

func handleListAccounts(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	state := manager.GetState()
	models.Respond(conn, req.ID, state)
}

func handleSetOAuthClient(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	clientID := models.GetOr(req, "clientId", "")
	clientSecret := models.GetOr(req, "clientSecret", "")
	if clientID == "" || clientSecret == "" {
		models.RespondError(conn, req.ID, "clientId and clientSecret are required")
		return
	}
	if err := manager.SetOAuthClient(clientID, clientSecret); err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	models.Respond(conn, req.ID, models.SuccessResult{Success: true, Message: "OAuth client saved"})
}

func handleStartAuth(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	authURL, sessionID, err := manager.StartAuth()
	if err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	models.Respond(conn, req.ID, struct {
		AuthURL   string `json:"authUrl"`
		SessionID string `json:"sessionId"`
	}{AuthURL: authURL, SessionID: sessionID})
}

func handleCancelAuth(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	sessionID := models.GetOr(req, "sessionId", "")
	manager.CancelAuth(sessionID)
	models.Respond(conn, req.ID, models.SuccessResult{Success: true})
}

func handleRemoveAccount(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	if accountID == "" {
		models.RespondError(conn, req.ID, "accountId is required")
		return
	}
	manager.RemoveAccount(accountID)
	models.Respond(conn, req.ID, models.SuccessResult{Success: true, Message: "account removed"})
}

func handleListCalendars(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	models.Respond(conn, req.ID, manager.ListCalendars(accountID))
}

func handleListEvents(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	calendarID := models.GetOr(req, "calendarId", "")
	models.Respond(conn, req.ID, manager.ListEvents(accountID, calendarID))
}

func handleCreateEvent(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	calendarID := models.GetOr(req, "calendarId", "")
	event, err := eventFromParams(req)
	if err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	created, err := manager.CreateEvent(accountID, calendarID, event)
	if err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	models.Respond(conn, req.ID, created)
}

func handleUpdateEvent(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	calendarID := models.GetOr(req, "calendarId", "")
	event, err := eventFromParams(req)
	if err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	if event.ID == "" {
		models.RespondError(conn, req.ID, "event.id is required for updateEvent")
		return
	}
	updated, err := manager.UpdateEvent(accountID, calendarID, event)
	if err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	models.Respond(conn, req.ID, updated)
}

func handleDeleteEvent(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	calendarID := models.GetOr(req, "calendarId", "")
	eventID := models.GetOr(req, "eventId", "")
	if err := manager.DeleteEvent(accountID, calendarID, eventID); err != nil {
		models.RespondError(conn, req.ID, err.Error())
		return
	}
	models.Respond(conn, req.ID, models.SuccessResult{Success: true, Message: "event deleted"})
}

func handleRefresh(conn *ipc.ConnWriter, req ipc.Request, manager *Manager) {
	accountID := models.GetOr(req, "accountId", "")
	manager.Refresh(accountID)
	models.Respond(conn, req.ID, models.SuccessResult{Success: true, Message: "refresh started"})
}

// eventFromParams decodes the "event" param object into an Event by
// round-tripping through JSON — params arrive as a generic map[string]any
// (there is no generic struct-decode helper in dankgo/ipc/params), and
// Event's json tags already match the field names QML sends.
func eventFromParams(req ipc.Request) (Event, error) {
	raw, ok := models.Get[map[string]any](req, "event")
	if !ok {
		return Event{}, fmt.Errorf("event object is required")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return Event{}, err
	}

	var wire struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Location    string `json:"location"`
		Description string `json:"description"`
		Start       string `json:"start"`
		End         string `json:"end"`
		AllDay      bool   `json:"allDay"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return Event{}, fmt.Errorf("invalid event object: %w", err)
	}

	start, err := parseWireTime(wire.Start, wire.AllDay)
	if err != nil {
		return Event{}, fmt.Errorf("invalid event.start: %w", err)
	}
	end, err := parseWireTime(wire.End, wire.AllDay)
	if err != nil {
		return Event{}, fmt.Errorf("invalid event.end: %w", err)
	}

	return Event{
		ID:          wire.ID,
		Title:       wire.Title,
		Location:    wire.Location,
		Description: wire.Description,
		Start:       start,
		End:         end,
		AllDay:      wire.AllDay,
	}, nil
}

func parseWireTime(s string, allDay bool) (time.Time, error) {
	if allDay {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			return t, nil
		}
	}
	return time.Parse(time.RFC3339, s)
}
