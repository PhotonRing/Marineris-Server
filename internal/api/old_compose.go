package api

import (
	"context"
	"net/http"
)

// A compose.yml older than this version of Marineris is no failure: what ran
// goes on. What needs the new file is refused with this code, and the web
// interface says which file to replace.
const codeOldCompose = "old_compose"

// oldComposeError is a new one each time, since callers say in its message what
// was not done.
func oldComposeError() *Error {
	return &Error{Status: http.StatusConflict, Code: codeOldCompose,
		Message: "compose.yml is older than this version of Marineris: replace it with the one of this version, then run “docker compose up -d”"}
}

// updateProblem is what keeps every stack from being updated: codeOldCompose, or
// nothing. When Docker does not tell, it is nothing.
func (s *Server) updateProblem(ctx context.Context) string {
	if s.updates == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, inspectWait)
	defer cancel()
	if s.updates.OldCompose(ctx) {
		return codeOldCompose
	}
	return ""
}

// oldComposeSuggestion is what the Status dashboard says of an older compose.yml, once
// whatever needs the new one, and the page to look at; "" when nothing does.
func oldComposeSuggestion(crowdsec, updates bool) (message, link string) {
	var needs string
	switch {
	case crowdsec && updates:
		needs, link = "the CrowdSec page and the Updates of your stacks need", "/crowdsec"
	case crowdsec:
		needs, link = "the CrowdSec page needs", "/crowdsec"
	case updates:
		needs, link = "the Updates of your stacks need", "/stacks"
	default:
		return "", ""
	}
	return "compose.yml is older than this version of Marineris. Everything runs as before, but " + needs + " the new one.", link
}
