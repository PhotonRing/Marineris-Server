package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
	"github.com/photonring/marineris-server/internal/store"
)

// A live log is sent as Server-Sent Events, in turns: the server ends the answer
// after liveTurn, and the browser asks again from where it was. The session and the
// rights are thus checked again at every turn, by Authelia and here, and nothing is
// kept between two turns.
//
//	event  data
//	lines    [{"container", "service", "at", "output", "text", "cut"}]
//	marker   {"what", "container", "service", "at", "exit_code", "nothing_runs"}
//	skipped  {"lines"}
//	end      {}: the turn is over, ask again at once
//
// The id of an event is the livelogs.Event.Position, which the browser sends back
// in Last-Event-ID. "end" also comes early, when a container that this User may not
// read joins the view: the next turn is the refusal. An answer that stops without "end" was cut: Marineris shut
// down, or Docker or the connection failed.

// lastWords is how long a browser that reads slowly has to take what was being
// sent when its view ends.
const lastWords = 2 * time.Second

func (s *Server) handleContainerLiveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	ref, err := containerRef(r)
	if err != nil {
		return err
	}
	err = s.liveLog(w, r, rc, "GET /api/containers/{id}/logs/live", livelogs.View{Container: ref})
	if cerrdefs.IsNotFound(err) {
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "there is no container with this name"}
	}
	return err
}

func (s *Server) handleStackLiveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	st, err := s.actionableStack(r.Context(), r)
	if err != nil {
		return noStackToRead(err)
	}
	return s.liveLog(w, r, rc, "GET /api/stacks/{name}/logs/live", livelogs.View{Stack: st.Name})
}

func (s *Server) handleServiceLiveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	st, svc, err := s.lookupService(r.Context(), r, s.actionableStack)
	if err != nil {
		return noStackToRead(err)
	}
	return s.liveLog(w, r, rc, "GET /api/stacks/{name}/services/{service}/logs/live", livelogs.View{Stack: st.Name, Service: svc})
}

// noStackToRead says in words what ends the view of a stack that is deleted
// meanwhile.
func noStackToRead(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "there is no stack with this name: it was deleted or renamed"}
	}
	return err
}

// liveLog answers with one turn of a view, whose right to read is asked for each
// container. route is that of the request, for the audit log.
func (s *Server) liveLog(w http.ResponseWriter, r *http.Request, rc *reqCtx, route string, v livelogs.View) error {
	v.Viewer = strconv.FormatInt(rc.user.ID, 10)
	v.MayRead = func(_ context.Context, c docker.Container) error { return s.mayReadLog(r, rc, route, c) }
	err := s.sendLiveLog(w, r, v)
	var tooMany livelogs.TooMany
	if errors.As(err, &tooMany) {
		return &Error{Status: http.StatusTooManyRequests, Code: "too_many", Message: tooMany.Error()}
	}
	if err == nil || cerrdefs.IsNotFound(err) {
		return err
	}
	return dockerErr(err)
}

// sendLiveLog answers with one turn of a view. The error is nil once something was
// sent: the answer has begun.
func (s *Server) sendLiveLog(w http.ResponseWriter, r *http.Request, v livelogs.View) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	if lines := r.URL.Query().Get("lines"); lines != "" {
		n, err := strconv.Atoi(lines)
		if err != nil || n < 1 || n > livelogs.MostLines {
			return badRequest(fmt.Sprintf("lines: must be a number from 1 to %d", livelogs.MostLines))
		}
		v.Lines = n
	}
	v.From = r.Header.Get("Last-Event-ID")

	// The turn is counted from the request, whose session and rights were checked, but
	// it does not end before the first event: until then the answer can be a refusal
	// or an error, and Docker has liveStart to begin.
	asked := time.Now()
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	defer context.AfterFunc(s.liveCtx, func() { cancel(nil) })()
	var timeUp atomic.Bool
	timer := time.AfterFunc(s.liveStart, func() {
		timeUp.Store(true)
		cancel(livelogs.ErrTurnOver)
	})
	defer timer.Stop()
	// Whoever does not read holds nothing back once the view is over.
	answer := http.NewResponseController(w)
	hurried := make(chan struct{})
	hurry := context.AfterFunc(ctx, func() {
		defer close(hurried)
		_ = answer.SetWriteDeadline(time.Now().Add(lastWords))
	})
	defer func() {
		if !hurry() {
			<-hurried
			_ = answer.SetWriteDeadline(time.Time{}) // the connection serves other requests
		}
	}()

	// What a container writes is shown as text: "<" needs no escape, which would make
	// it six times as long.
	data := json.NewEncoder(w)
	data.SetEscapeHTML(false)
	begun := false
	position := v.From
	send := func(e livelogs.Event) error {
		if !begun {
			begun = true
			timer.Reset(max(0, s.liveTurn-time.Since(asked)))
			w.Header().Set("Content-Type", "text/event-stream")
		}
		position = e.Position
		if _, err := fmt.Fprintf(w, "id: %s\nevent: %s\ndata: ", e.Position, e.Kind); err != nil {
			return err
		}
		if err := data.Encode(e.Data); err != nil { // with the end of the line
			return err
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
		return answer.Flush()
	}
	err := s.liveLogs.Follow(ctx, v, send)
	switch {
	case !begun && ctx.Err() != nil && errors.Is(err, context.Canceled): // nothing was found out
		if timeUp.Load() {
			return &Error{Status: http.StatusGatewayTimeout, Code: "docker", Message: "Docker does not answer"}
		}
		return &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Marineris is shutting down"}
	case !begun:
		return err
	case timeUp.Load() && s.liveCtx.Err() == nil:
		_ = send(livelogs.Event{Kind: "end", Data: struct{}{}, Position: position})
	default:
		// A container that joined may not be read (MayRead): the next turn is refused,
		// and says why.
		if refusal := (*Error)(nil); errors.As(err, &refusal) {
			_ = send(livelogs.Event{Kind: "end", Data: struct{}{}, Position: position})
		}
	}
	return nil
}

// EndLiveViews ends every live view at once, before Marineris exits.
func (s *Server) EndLiveViews() { s.endLive() }
