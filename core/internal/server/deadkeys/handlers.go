package deadkeys

import (
	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
)

func HandleRequest(conn *ipc.ConnWriter, req ipc.Request, m *Manager) {
	switch req.Method {
	case "deadkeys.getState":
		conn.Respond(req.ID, m.GetState())
	case "deadkeys.setEnabled":
		enabled, err := params.Bool(req.Params, "enabled")
		if err != nil {
			conn.RespondError(req.ID, err.Error())
			return
		}
		if err := m.SetEnabled(enabled, params.StringOpt(req.Params, "locale", "")); err != nil {
			conn.RespondError(req.ID, err.Error())
			return
		}
		conn.Respond(req.ID, m.GetState())
	case "deadkeys.setLayout":
		index, err := params.Int(req.Params, "index")
		if err != nil || index < 0 {
			conn.RespondError(req.ID, "index is required")
			return
		}
		m.SetLayout(uint32(index))
		conn.Respond(req.ID, m.GetState())
	default:
		conn.RespondError(req.ID, "unknown method: "+req.Method)
	}
}
