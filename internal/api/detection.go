package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

// openedDetection is a line of the list with the requests CrowdSec kept of it,
// oldest first: some of them only, Requests says how many there were.
type openedDetection struct {
	detectionView
	Kept []requestView `json:"requests_kept"`
}

// requestView is a request that led to a Detection. Whoever sent it chose
// nearly all of it: each text is ready to be shown as text (plainText), and
// empty when CrowdSec did not note it.
type requestView struct {
	At        *time.Time `json:"at"`
	Method    string     `json:"method"`
	Host      string     `json:"host"`
	Path      string     `json:"path"` // with the query
	Status    string     `json:"status"`
	UserAgent string     `json:"user_agent"`
}

// requestsKept leaves out the log lines that are not requests.
func requestsKept(a *crowdsec.Alert) []requestView {
	out := []requestView{}
	for _, e := range a.Events {
		r := requestView{
			Method:    plainText(e.Get(crowdsec.MetaMethod), shownWord),
			Host:      plainText(e.Get(crowdsec.MetaHost), shownHost),
			Path:      plainText(e.Get(crowdsec.MetaPath), shownPath),
			Status:    plainText(e.Get(crowdsec.MetaStatus), shownWord),
			UserAgent: plainText(e.Get(crowdsec.MetaUserAgent), shownAgent),
		}
		if r == (requestView{}) {
			continue
		}
		if at, err := time.Parse(time.RFC3339, e.Get(crowdsec.MetaTime)); err == nil {
			r.At = &at
		}
		out = append(out, r)
	}
	return out
}

var errDetectionGone = &Error{Status: http.StatusNotFound, Code: "not_found",
	Message: "this Detection is no longer there: CrowdSec keeps them 7 days at most, and fewer days when there are many"}

// handleDetection opens one Detection, read from CrowdSec at that moment. What
// CrowdSec holds and is not a Detection is not there.
func (s *Server) handleDetection(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	alert, err := s.CrowdSec.Alert(r.Context(), id)
	if errors.Is(err, crowdsec.ErrNotFound) {
		return errDetectionGone
	}
	if err != nil {
		return s.failedCrowdSec(err)
	}
	if !isDetection(alert) {
		return errDetectionGone
	}
	routes, err := s.Store.ListRoutes(r.Context())
	if err != nil {
		return err
	}
	return ok(w, openedDetection{newRouteFinder(routes).view(summarize(alert)), requestsKept(alert)})
}
