package webhooks

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"github.com/photonring/marineris-server/internal/message"
)

// What a format does with a token.
const (
	TokenOptional = "optional"
)

// Format is how the messages are written for an app.
type Format struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"`
	// write makes the request that carries a message.
	write func(Target, message.Message) (request, error)
}

// request is what is sent: always a POST of JSON.
type request struct {
	address string
	header  http.Header
	body    []byte
}

// Formats are those offered, in the order of the form.
var Formats = []Format{
	{ID: "generic", Name: "Generic JSON", Token: TokenOptional, write: generic},
}

// FormatOf returns the format of that ID.
func FormatOf(id string) (Format, bool) {
	for _, f := range Formats {
		if f.ID == id {
			return f, true
		}
	}
	return Format{}, false
}

// genericBody is a promise to the scripts that read it: fields may be added,
// never removed or given another meaning, unless Version changes.
type genericBody struct {
	Version int            `json:"version"`
	Server  string         `json:"server"`
	Event   message.Event  `json:"event"`
	Link    string         `json:"link"`
	Alerts  []genericAlert `json:"alerts"`
}

type genericAlert struct {
	ID         string        `json:"id"`
	Event      message.Event `json:"event"`
	Level      message.Level `json:"level"`
	Type       string        `json:"type"`
	Title      string        `json:"title"`
	Subject    string        `json:"subject"`
	Value      string        `json:"value"`
	OpenedAt   string        `json:"opened_at"`
	ResolvedAt *string       `json:"resolved_at"`
}

func generic(t Target, m message.Message) (request, error) {
	b := genericBody{Version: 1, Server: m.Server, Event: m.Event(), Link: m.Link, Alerts: []genericAlert{}}
	for _, a := range m.Alerts {
		g := genericAlert{ID: a.ID, Event: a.Event, Level: a.Level, Type: a.Type, Title: a.Title, Subject: a.Subject, Value: a.Value, OpenedAt: a.OpenedAt.Format(time.RFC3339)}
		if !a.ResolvedAt.IsZero() {
			at := a.ResolvedAt.Format(time.RFC3339)
			g.ResolvedAt = &at
		}
		b.Alerts = append(b.Alerts, g)
	}
	body, err := encode(b)
	return request{address: t.Address, header: bearer(t.Token), body: body}, err
}

// bearer is the header of a token, if there is one.
func bearer(token string) http.Header {
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}
