package api

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/certs"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	alertCertificateLate = "certificate_late"
	// The subject is the names of the certificate: it stays the same once renewed.
	kindCertificate = "certificate"
)

const (
	// certificateCritical: a late certificate this near its end is critical.
	certificateCritical = 7 * 24 * time.Hour
	certificatesEvery   = time.Hour
	// certificatesRetry is the wait after a check that could not judge.
	certificatesRetry = time.Minute
	// certificatesTimeout bounds the handshakes of a check, all together.
	certificatesTimeout = 2 * time.Minute
)

// certificateWatch checks the certificates apart from the rounds, which do not
// wait for the handshakes: a check begins at one round and is told at a later
// one. Only the rounds use it, one at a time.
type certificateWatch struct {
	checking bool
	last     time.Time     // when the last check began; zero before the first
	wait     time.Duration // from last to the next one
	checked  chan certificateCheck
}

// certificateCheck is what a check found; judged is false when it could not tell.
type certificateCheck struct {
	found  []alerts.Finding
	judged bool
}

// lateCertificates gives what the last check found, once. It begins the next one
// when it is time. While this type of Alert is off there is none, and the first
// one comes as soon as it is on again.
func (s *Server) lateCertificates(at time.Time, on bool) (found []alerts.Finding, judged bool) {
	w := &s.certificates
	if s.Certs == nil {
		return nil, false
	}
	select {
	case c := <-w.checked:
		w.checking = false
		if !c.judged {
			w.wait = certificatesRetry
		}
		found, judged = c.found, c.judged
	default:
	}
	if !on {
		w.last = time.Time{}
		return nil, false
	}
	// Before the last one: the clock was set back.
	due := w.last.IsZero() || at.Before(w.last) || at.Sub(w.last) >= w.wait
	if due && !w.checking {
		w.checking, w.last, w.wait = true, at, certificatesEvery
		s.bg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), certificatesTimeout)
			defer cancel()
			w.checked <- s.checkCertificates(ctx, at)
		})
	}
	return found, judged
}

func (s *Server) checkCertificates(ctx context.Context, at time.Time) certificateCheck {
	st, err := s.Store.GetSettings(ctx)
	if err != nil {
		s.Log.Warn("the certificates cannot be checked", "err", err)
		return certificateCheck{}
	}
	hosts, err := s.servedHosts(ctx, st)
	if err != nil {
		s.Log.Warn("the certificates cannot be checked", "err", err)
		return certificateCheck{}
	}
	open, err := s.alerts.Open(ctx)
	if err != nil {
		return certificateCheck{} // logged by the Keeper
	}
	served := s.Certs.CheckAll(ctx, hosts)
	if len(served) > 0 && !slices.ContainsFunc(served, func(c certs.Status) bool { return !c.NoAnswer }) {
		return certificateCheck{}
	}
	return certificateCheck{found: certificateFindings(served, open, at), judged: true}
}

// certificateFindings has one Finding for each certificate, however many hosts
// it serves. A host that got none this time says nothing of the one it had: the
// open Alert that covers it stays.
func certificateFindings(served []certs.Status, open []store.Alert, at time.Time) []alerts.Finding {
	bySubject := map[string]certs.Status{}
	var without []string
	for _, c := range served {
		if !c.Served() {
			without = append(without, c.Host)
			continue
		}
		subject := certificateSubject(c.DNSNames)
		// Renewed between two handshakes: the new one counts.
		if other, ok := bySubject[subject]; !ok || c.NotAfter.After(other.NotAfter) {
			bySubject[subject] = c
		}
	}
	found := []alerts.Finding{}
	for subject, c := range bySubject {
		found = append(found, certificateFinding(subject, c, at))
	}
	for _, a := range open {
		if _, ok := bySubject[a.Subject]; ok || a.Kind != kindCertificate {
			continue
		}
		names := strings.Split(a.Subject, ", ")
		if slices.ContainsFunc(without, func(host string) bool { return certs.Cover(names, host) }) {
			found = append(found, alerts.Finding{Subject: a.Subject, Unread: true})
		}
	}
	return found
}

func certificateSubject(names []string) string {
	return strings.Join(slices.Sorted(slices.Values(names)), ", ")
}

func certificateFinding(subject string, c certs.Status, at time.Time) alerts.Finding {
	f := alerts.Finding{Subject: subject}
	if !c.LateAt(at) {
		return f
	}
	left := c.NotAfter.Sub(at)
	f.Type, f.Level = alertCertificateLate, store.AlertWarning
	if left < certificateCritical {
		f.Level = store.AlertCritical
	}
	f.Figures = store.AlertFigures{Ends: c.NotAfter.UTC(), Expired: left < 0}
	return f
}
