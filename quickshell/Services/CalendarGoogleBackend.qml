pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services

// Talks to the DMS core socket's "googlecalendar." namespace (see
// core/internal/server/googlecalendar) — the same DMSService client every
// other Go-backed capability uses (Tailscale, network, bluetooth, ...),
// not CalendarDankBackend's separate ad-hoc socket to an external daemon.
//
// Owns every connected Google account at once (rather than one instance
// per account) so multi-account support lives here as plain data, not as
// N component instances. Calendar/event ids are namespaced
// "google:<accountId>:<calendarId>[:<eventId>]" so they route back to the
// right account without a separate lookup table.
Item {
    id: root
    readonly property var log: Log.scoped("CalendarGoogleBackend")

    property bool available: false
    property var accounts: [] // [{id, provider, email}]
    property var eventsByDate: ({})
    property string lastError: ""

    readonly property bool hasAccounts: accounts.length > 0

    Component.onCompleted: {
        if (DMSService.isConnected)
            checkAvailability();
    }

    Connections {
        target: DMSService

        function onConnectionStateChanged() {
            if (DMSService.isConnected) {
                checkAvailability();
                ensureSubscription();
            }
        }

        function onCapabilitiesReceived() {
            checkAvailability();
        }

        function onGooglecalendarStateUpdate(data) {
            applyUpdate(data);
        }
    }

    function checkAvailability() {
        if (!DMSService.isConnected || DMSService.capabilities.length === 0)
            return;
        const wasAvailable = available;
        available = DMSService.capabilities.includes("googlecalendar");
        if (available && !wasAvailable) {
            ensureSubscription();
            listAccounts();
        }
    }

    function ensureSubscription() {
        if (!available || !DMSService.isConnected)
            return;
        if (DMSService.activeSubscriptions.includes("googlecalendar"))
            return;
        if (DMSService.activeSubscriptions.includes("all"))
            return;
        DMSService.addSubscription("googlecalendar");
    }

    function listAccounts() {
        if (!available)
            return;
        DMSService.sendRequest("googlecalendar.listAccounts", null, response => {
            if (response.result)
                applyUpdate(response.result);
        });
    }

    function applyUpdate(data) {
        if (!data)
            return;
        accounts = data.accounts || [];
        if (data.errors) {
            const first = Object.values(data.errors)[0];
            lastError = first || "";
        }
        eventsByDate = _buildEventsByDate(data.accounts || [], data.events || {});
    }

    // Mirrors CalendarDankBackend's day-span expansion so multi-day events
    // render consistently across backends.
    function _buildEventsByDate(accountList, eventsByAccount) {
        const accountEmail = {};
        for (const a of accountList)
            accountEmail[a.id] = a.email;

        const map = {};
        for (const accountId in eventsByAccount) {
            const byCalendar = eventsByAccount[accountId] || {};
            for (const calendarId in byCalendar) {
                for (const raw of byCalendar[calendarId] || []) {
                    const ev = _decorate(raw, accountId, calendarId, accountEmail[accountId] || "");
                    _insertIntoDateMap(map, ev);
                }
            }
        }
        return map;
    }

    function _decorate(raw, accountId, calendarId, accountEmail) {
        const allDay = !!raw.allDay;
        return {
            "id": "google:" + accountId + ":" + calendarId + ":" + raw.id,
            "calendarId": "google:" + accountId + ":" + calendarId,
            "title": raw.title,
            "location": raw.location || "",
            "description": raw.description || "",
            "url": raw.url || "",
            "start": _parseEventDate(raw.start, allDay),
            "end": _parseEventDate(raw.end, allDay),
            "allDay": allDay,
            "calendar": raw.calendarName || "Google Calendar",
            "account": accountEmail,
            "color": raw.color || "#4285F4",
            "readOnly": !!raw.readOnly,
            "provider": "google"
        };
    }

    // The Go backend sends all-day dates as UTC midnight (e.g.
    // "2026-09-19T00:00:00Z" — a Google Calendar date has no timezone of
    // its own). Parsing that with plain `new Date(iso)` reads it as a UTC
    // instant, and the local getFullYear/getMonth/getDate used everywhere
    // else here would then roll it back a day for any viewer west of UTC.
    // Read the calendar-date fields directly instead, so an all-day event
    // lands on the date Google says regardless of local timezone.
    function _parseEventDate(iso, allDay) {
        if (!allDay)
            return new Date(iso);
        const d = new Date(iso);
        return new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate());
    }

    function _insertIntoDateMap(map, ev) {
        const lastInstant = ev.allDay ? new Date(ev.end.getTime() - 1) : ev.end;
        let cur = new Date(ev.start.getFullYear(), ev.start.getMonth(), ev.start.getDate());
        let endDay = new Date(lastInstant.getFullYear(), lastInstant.getMonth(), lastInstant.getDate());
        if (endDay < cur)
            endDay = new Date(cur);
        const isMultiDay = endDay.getTime() !== cur.getTime();
        while (cur <= endDay) {
            const key = Qt.formatDate(cur, "yyyy-MM-dd");
            if (!map[key])
                map[key] = [];
            const dayEv = Object.assign({}, ev, {
                "isMultiDay": isMultiDay
            });
            if (!map[key].some(e => e.id === dayEv.id))
                map[key].push(dayEv);
            cur.setDate(cur.getDate() + 1);
        }
    }

    // writableCalendars() has no per-calendar UI concept yet (Google
    // exposes calendars via listCalendars, not through the merged event
    // cache) — every connected account's primary calendar is offered as
    // "<email>" so CalendarEventEditor's picker has something routable;
    // a full per-calendar picker is a natural follow-up once the settings
    // UI surfaces listCalendars results.
    function writableCalendars() {
        return accounts.map(a => ({
                    "id": "google:" + a.id + ":primary",
                    "name": a.email,
                    "provider": "google"
                }));
    }

    function isGoogleId(id) {
        return typeof id === "string" && id.indexOf("google:") === 0;
    }

    function _parseCompositeId(id) {
        const parts = (id || "").split(":");
        // ["google", accountId, calendarId, eventId?]
        return {
            "accountId": parts[1] || "",
            "calendarId": parts[2] || "",
            "eventId": parts.length > 3 ? parts.slice(3).join(":") : ""
        };
    }

    function _toWireEvent(fields, eventId) {
        return {
            "id": eventId || "",
            "title": fields.summary || fields.title || "",
            "location": fields.location || "",
            "description": fields.description || "",
            "start": fields.start,
            "end": fields.end,
            "allDay": !!fields.allDay
        };
    }

    function createEvent(fields, callback) {
        const ref = _parseCompositeId(fields.calendarId);
        if (!ref.accountId) {
            if (callback)
                callback({
                    "error": "no Google calendar selected"
                });
            return;
        }
        DMSService.sendRequest("googlecalendar.createEvent", {
            "accountId": ref.accountId,
            "calendarId": ref.calendarId,
            "event": _toWireEvent(fields, "")
        }, response => {
            if (response.error)
                root.log.warn("createEvent failed: " + response.error);
            if (callback)
                callback(response);
        });
    }

    function updateEvent(id, fields, callback) {
        const ref = _parseCompositeId(id);
        if (!ref.accountId || !ref.eventId) {
            if (callback)
                callback({
                    "error": "invalid Google event id"
                });
            return;
        }
        DMSService.sendRequest("googlecalendar.updateEvent", {
            "accountId": ref.accountId,
            "calendarId": ref.calendarId,
            "event": _toWireEvent(fields, ref.eventId)
        }, response => {
            if (response.error)
                root.log.warn("updateEvent failed: " + response.error);
            if (callback)
                callback(response);
        });
    }

    function deleteEvent(id, callback) {
        const ref = _parseCompositeId(id);
        if (!ref.accountId || !ref.eventId) {
            if (callback)
                callback({
                    "error": "invalid Google event id"
                });
            return;
        }
        DMSService.sendRequest("googlecalendar.deleteEvent", {
            "accountId": ref.accountId,
            "calendarId": ref.calendarId,
            "eventId": ref.eventId
        }, response => {
            if (response.error)
                root.log.warn("deleteEvent failed: " + response.error);
            if (callback)
                callback(response);
        });
    }

    function setOAuthClient(clientId, clientSecret, callback) {
        DMSService.sendRequest("googlecalendar.setOAuthClient", {
            "clientId": clientId,
            "clientSecret": clientSecret
        }, response => {
            if (response.error) {
                root.log.warn("setOAuthClient failed: " + response.error);
                ToastService.showError(I18n.tr("Failed to save Google OAuth client", "Toast shown when saving Google Calendar OAuth credentials fails"), response.error);
            }
            if (callback)
                callback(response);
        });
    }

    function startAuth(callback) {
        DMSService.sendRequest("googlecalendar.startAuth", null, response => {
            if (response.error) {
                root.log.warn("startAuth failed: " + response.error);
                ToastService.showError(I18n.tr("Failed to start Google sign-in", "Toast shown when starting the Google Calendar OAuth flow fails"), response.error);
            } else if (response.result && response.result.authUrl) {
                Qt.openUrlExternally(response.result.authUrl);
            }
            if (callback)
                callback(response);
        });
    }

    function removeAccount(accountId, callback) {
        DMSService.sendRequest("googlecalendar.removeAccount", {
            "accountId": accountId
        }, response => {
            if (callback)
                callback(response);
        });
    }

    function refresh(accountId) {
        if (!available)
            return;
        DMSService.sendRequest("googlecalendar.refresh", {
            "accountId": accountId || ""
        }, () => {});
    }
}
