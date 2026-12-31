package api

import (
	"errors"
	"net/http"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

// volumeView is a volume as the pages get it: a Network share gives its kind and
// its address, never its options.
type volumeView struct {
	docker.Volume
	Share *stacks.ShareAddress `json:"share,omitempty"`
}

func volumeViews(vols []docker.Volume) []volumeView {
	out := []volumeView{}
	for _, v := range vols {
		out = append(out, volumeView{v, stacks.ShareIn(v)})
	}
	return out
}

// handleStackVolumes lists the volumes that go with a stack deleted with them:
// the page says what is lost, and what stays on another machine.
func (s *Server) handleStackVolumes(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	st, err := s.storedStack(r.Context(), r)
	if err != nil {
		return err
	}
	switch err := s.Stacks.CheckName(r.Context(), st.Name); {
	case errors.Is(err, stacks.ErrOwnProject):
		return ok(w, volumeViews(nil)) // as for its deletion, they are Marineris's
	case err != nil:
		return err
	}
	vols, err := s.Stacks.VolumesToRemove(r.Context(), st.Name)
	if err != nil {
		return dockerErr(err)
	}
	return ok(w, volumeViews(vols))
}
