package updates

import (
	"context"
	"errors"
)

// ErrOldCompose is returned while Marineris runs with a compose.yml from before
// 0.2.8, whose socket proxy lets no image be tagged: the Previous image could
// not come back.
var ErrOldCompose = errors.New("updates: compose.yml is too old: the socket proxy refuses to tag and delete images")

// CheckCompose returns ErrOldCompose when compose.yml is too old for Updates and
// returns, and another error when Docker does not tell.
func (m *Manager) CheckCompose(ctx context.Context) error {
	may, err := m.Docker.MayChangeImages(ctx)
	if err != nil {
		return err
	}
	m.mayChangeImages.Store(may)
	if !may {
		return ErrOldCompose
	}
	return nil
}

// OldCompose is CheckCompose for the pages, which ask often. A refusal is asked
// again each time: the new file is noticed by itself. A permission is
// remembered, because Docker logs each question as an error of its own.
func (m *Manager) OldCompose(ctx context.Context) bool {
	return !m.mayChangeImages.Load() && errors.Is(m.CheckCompose(ctx), ErrOldCompose)
}
