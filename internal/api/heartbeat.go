package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/outbound"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/webhooks"
)

// The Heartbeat: a call to an outside service every minute, which warns when the
// calls stop. Its address is judged, sealed and shown as those of the webhooks.

const (
	heartbeatEvery = time.Minute
	// watchStuck is the time after the last round of the watch from which nothing
	// is called: the outside service then says that something is wrong.
	watchStuck = 2 * time.Minute
)

type heartbeatView struct {
	On bool `json:"on"`
	// Scheme and Host are empty when it is off, or when the stored address cannot
	// be read.
	Scheme        string            `json:"scheme"`
	Host          string            `json:"host"`
	Place         outbound.Place    `json:"place"`
	LastSuccessAt *time.Time        `json:"last_success_at"`
	LastFailure   *heartbeatFailure `json:"last_failure"`
	// Watching is false while the watch is stuck: nothing is called.
	Watching bool `json:"watching"`
}

type heartbeatFailure struct {
	At time.Time `json:"at"`
	// Status is that of the answer; 0 when there was none.
	Status int `json:"status"`
	// Why there was none, when it is known.
	Why string `json:"why,omitempty"`
}

// heartbeatView shows the Heartbeat; h is nil when it is off.
func (s *Server) heartbeatView(h *store.Heartbeat) heartbeatView {
	v := heartbeatView{Watching: s.watching(time.Now())}
	if h == nil {
		return v
	}
	t := s.heartbeatTarget(h.Target)
	v.On, v.Place, v.LastSuccessAt = true, t.Place, h.LastSuccessAt
	v.Scheme, v.Host = t.Shown()
	if h.LastFailureAt != nil {
		v.LastFailure = &heartbeatFailure{At: *h.LastFailureAt, Status: h.LastFailureStatus, Why: outbound.Reason(h.LastFailureWhy).Text()}
	}
	return v
}

// heartbeatTarget opens a sealed address: empty when it cannot be read (another
// master key).
func (s *Server) heartbeatTarget(sealed string) webhooks.Target {
	t, err := webhooks.OpenHeartbeat(s.Box, sealed)
	if err != nil {
		return webhooks.Target{}
	}
	return t
}

// heartbeat returns the Heartbeat, nil when it is off.
func (s *Server) heartbeat(ctx context.Context) (*store.Heartbeat, error) {
	h, err := s.Store.GetHeartbeat(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return h, err
}

func (s *Server) handleHeartbeatGet(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	h, err := s.heartbeat(r.Context())
	if err != nil {
		return err
	}
	return ok(w, s.heartbeatView(h))
}

// handleHeartbeatPut saves an address and calls it at once. It stays saved when
// the call fails: the service may only be away.
func (s *Server) handleHeartbeatPut(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		Address string `json:"address"`
		// Local: the address is on the local network. The Owner's choice.
		Local bool `json:"local"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	with, err := s.webhookContext(r, rc)
	if err != nil {
		return err
	}
	with.hosts = with.hosts.RefusingRoutes()
	var details string
	h, err := s.Store.SetHeartbeatTarget(r.Context(), func(sealed string) (string, error) {
		saved := s.heartbeatTarget(sealed)
		next := saved
		if err := (addressRequest{Address: &req.Address, Local: &req.Local}).place(with, &next); err != nil {
			return "", err
		}
		details = heartbeatDiff(saved, next)
		if next == saved {
			return sealed, nil
		}
		return webhooks.SealHeartbeat(s.Box, next)
	})
	if errors.Is(err, errLocalWebhook) {
		return s.refuseToNonOwner(r, rc, errNotAllowed.Code, "heartbeat", "only the Owner adds or changes a Heartbeat on the local network")
	}
	if err != nil {
		return err
	}
	s.audit(r, rc, "alert.heartbeat", "", true, details)

	ctx := context.WithoutCancel(r.Context())
	call := webhookTestView{Why: "Marineris has not finished checking the server in the last two minutes"}
	if s.watching(time.Now()) {
		res, err := s.callHeartbeat(ctx, h)
		if err != nil {
			return err
		}
		call = webhookTestView{res, res.Why.Text()}
	}
	if h, err = s.heartbeat(ctx); err != nil {
		return err
	}
	return ok(w, struct {
		heartbeatView
		Call webhookTestView `json:"call"`
	}{s.heartbeatView(h), call})
}

// heartbeatDiff says what changed, for the audit log: of the address, only that
// it did.
func heartbeatDiff(from, to webhooks.Target) string {
	if from.Address != "" {
		return strings.Join(append([]string{hostDiff(from, to)}, addressDiff(from, to)...), "; ")
	}
	_, host := to.Shown()
	if to.Place == outbound.LocalNetwork {
		host += "; on the local network"
	}
	return "on: " + host
}

// handleHeartbeatDelete turns it off. Every Administrator may, as with a webhook.
func (s *Server) handleHeartbeatDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	h, err := s.Store.GetHeartbeat(r.Context())
	if err != nil {
		return err
	}
	if err := s.Store.DeleteHeartbeat(r.Context()); err != nil {
		return err
	}
	_, host := s.heartbeatTarget(h.Target).Shown()
	s.audit(r, rc, "alert.heartbeat", "", true, "off: "+host)
	return ok(w, s.heartbeatView(nil))
}

// KeepHeartbeat calls the outside service every minute, until ctx ends.
func (s *Server) KeepHeartbeat(ctx context.Context) {
	tick := time.NewTicker(heartbeatEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.beat(ctx, time.Now())
		}
	}
}

// beat makes the call of a minute, unless the Heartbeat is off or the watch is
// stuck. One that fails opens no Alert: the outside service is the one that warns.
func (s *Server) beat(ctx context.Context, at time.Time) {
	if !s.watching(at) {
		return
	}
	h, err := s.heartbeat(ctx)
	if err == nil && h != nil {
		_, err = s.callHeartbeat(ctx, h)
	}
	if err != nil && ctx.Err() == nil {
		s.Log.Error("the Heartbeat was not sent: its settings cannot be read", "err", err)
	}
}

// watching tells whether a round of the watch ended lately.
func (s *Server) watching(at time.Time) bool {
	ended := s.watchEnded.Load()
	return ended != nil && at.Sub(*ended) <= watchStuck
}

// callHeartbeat calls the address once, judged by the hosts of this moment, and
// notes how it went.
func (s *Server) callHeartbeat(ctx context.Context, h *store.Heartbeat) (webhooks.Result, error) {
	t := s.heartbeatTarget(h.Target)
	if t.Address == "" {
		return webhooks.Result{}, nil // the page says that it cannot be read
	}
	hosts, err := s.ownHosts(ctx)
	if err != nil {
		return webhooks.Result{}, err
	}
	res := s.Webhooks.Beat(ctx, hosts, t)
	if ctx.Err() != nil {
		return res, nil // Marineris is stopping: no answer means nothing
	}
	var failure *store.HeartbeatFailure
	if !res.OK {
		failure = &store.HeartbeatFailure{Status: res.Status, Why: string(res.Why)}
	}
	if err := s.Store.RecordHeartbeat(ctx, h.Target, failure); err != nil {
		s.Log.Error("how the Heartbeat went was not recorded", "err", err)
	}
	return res, nil
}
