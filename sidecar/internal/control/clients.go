package control

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/clients"
)

// AI client setup: detect the clients installed for this user and add or remove Pigeonhole
// in their MCP configuration. Owner only, like the rest of the control API: agents never
// reach it. No approval happens here; the client asks for it when it first connects.

func (a *API) clientRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/clients", a.listClients)
	m.HandleFunc("POST /api/clients/{id}/connect", a.connectClient)
	m.HandleFunc("POST /api/clients/{id}/disconnect", a.disconnectClient)
}

// BridgePath is the absolute path of this executable: the stdio bridge Claude Desktop runs.
func BridgePath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func (a *API) clientTarget() clients.Target {
	t := clients.Target{BridgePath: a.d.BridgePath}
	if p := a.mcpPort.Load(); p > 0 {
		t.MCPURL = fmt.Sprintf("http://127.0.0.1:%d/mcp", p)
	}
	return t
}

type clientsView struct {
	MCPURL     string           `json:"mcp_url"`
	BridgePath string           `json:"bridge_path"`
	Clients    []clients.Status `json:"clients"`
}

func (a *API) listClients(w http.ResponseWriter, r *http.Request) {
	if a.d.Clients == nil {
		writeErr(w, http.StatusServiceUnavailable, "client detection is unavailable")
		return
	}
	t := a.clientTarget()
	writeJSON(w, http.StatusOK, clientsView{MCPURL: t.MCPURL, BridgePath: t.BridgePath, Clients: a.d.Clients.List(t)})
}

func (a *API) connectClient(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Replace bool `json:"replace"`
	}
	if r.ContentLength != 0 && !decode(w, r, &body) {
		return
	}
	a.clientEdit(w, r, "client.connect", func(m *clients.Manager, id string, t clients.Target) (clients.Result, error) {
		return m.Connect(id, t, body.Replace)
	})
}

func (a *API) disconnectClient(w http.ResponseWriter, r *http.Request) {
	a.clientEdit(w, r, "client.disconnect", func(m *clients.Manager, id string, t clients.Target) (clients.Result, error) {
		return m.Disconnect(id, t)
	})
}

func (a *API) clientEdit(w http.ResponseWriter, r *http.Request, action string, fn func(*clients.Manager, string, clients.Target) (clients.Result, error)) {
	if a.d.Clients == nil {
		writeErr(w, http.StatusServiceUnavailable, "client detection is unavailable")
		return
	}
	id := r.PathValue("id")
	res, err := fn(a.d.Clients, id, a.clientTarget())
	var ce *clients.ConflictError
	switch {
	case errors.Is(err, clients.ErrUnknown):
		writeErr(w, http.StatusNotFound, "unknown client")
	case errors.As(err, &ce):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "conflict", "existing": ce.Existing})
	case errors.Is(err, clients.ErrNotInstalled):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "not_installed"})
	case errors.Is(err, clients.ErrUnsafe):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": "unsafe"})
	case errors.Is(err, clients.ErrConfig):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": "config"})
	case err != nil:
		a.d.Log.Error().Err(err).Str("client", id).Msg("control: " + action)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "failed"})
	default:
		if res.Changed {
			// Client id and file path only: never the file's content.
			a.audit(r.Context(), action, id, "ok", res.Status.ConfigPath)
		}
		writeJSON(w, http.StatusOK, res)
	}
}
