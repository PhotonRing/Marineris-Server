package api

import (
	"context"
	"time"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// volumeChange is a volume that Docker has otherwise than the file says. It holds no
// option: they can hold a password.
type volumeChange struct {
	Name string `json:"name"` // in the file
	// Is is the kind of Network share of Docker's volume, "" for an ordinary one,
	// and Wants that of the file.
	Is    stacks.ShareKind `json:"is"`
	Wants stacks.ShareKind `json:"wants"`
}

// volumeChanges compares the volumes of a stack with Docker's, at each reading. It
// tells of none when the file cannot be read or Docker does not answer.
func (s *Server) volumeChanges(ctx context.Context, st *store.Stack) []volumeChange {
	out := []volumeChange{}
	if s.Stacks == nil {
		return out
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	declared, err := s.Stacks.DeclaredVolumes(ctx, st.Name, []byte(st.Compose), []byte(env))
	if err != nil {
		return out
	}
	for _, v := range declared {
		if v.Differs {
			out = append(out, volumeChange{Name: v.Key, Is: v.Is, Wants: v.Wants})
		}
	}
	return out
}
