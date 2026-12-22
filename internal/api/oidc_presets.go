package api

import (
	_ "embed"
	"encoding/json"
	"net/http"

	"github.com/photonring/marineris-server/internal/store"
)

// oidcPreset is what Marineris knows of an app that can be an OIDC client: what
// to fill the form with, and what to paste into the app. All of it is in
// oidc_presets.json, which the demo reads too.
//
// Callback addresses and the values of the instructions are templates, filled in
// by the web interface: {app} is the address of the app, without a slash at the
// end; {issuer}, {client_id} and {secret} are those of the client.
type oidcPreset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// About is what to know before creating the client.
	About     string   `json:"about"`
	Callbacks []string `json:"callback_addresses"`
	store.OIDCClientOptions
	// NeedsEmail: the app refuses a User without an e-mail address.
	NeedsEmail bool             `json:"needs_email"`
	Steps      []oidcPresetStep `json:"steps"`
}

type oidcPresetStep struct {
	Title  string            `json:"title"`
	Text   string            `json:"text"`
	Fields []oidcPresetField `json:"fields,omitempty"`
}

// oidcPresetField is a value to paste: Label is the name the app gives the
// field, or the variable.
type oidcPresetField struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Help  string `json:"help,omitempty"`
}

//go:embed oidc_presets.json
var oidcPresetsJSON []byte

var oidcPresets = func() (all []*oidcPreset) {
	if err := json.Unmarshal(oidcPresetsJSON, &all); err != nil {
		panic("oidc_presets.json: " + err.Error())
	}
	return all
}()

// presetByID is nil for a client without a preset, or whose preset is gone.
func presetByID(id string) *oidcPreset {
	for _, p := range oidcPresets {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// applyPreset gives a new client the options of its preset, if it has one; the
// request may still ask for others.
func applyPreset(c *store.OIDCClient, id string) error {
	const field = "preset"
	if id == "" {
		return nil
	}
	p := presetByID(id)
	if p == nil {
		return fieldError(field, "no such preset")
	}
	if c.Public {
		return fieldError(field, p.Name+" keeps a secret, so it cannot be a Public client")
	}
	c.Preset, c.OIDCClientOptions = p.ID, p.OIDCClientOptions
	return nil
}

func (s *Server) handleOIDCPresetList(w http.ResponseWriter, _ *http.Request, _ *reqCtx) error {
	return ok(w, oidcPresets)
}
