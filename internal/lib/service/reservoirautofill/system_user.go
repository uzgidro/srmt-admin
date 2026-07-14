package reservoirautofill

import (
	"context"
	"log/slog"
	"sync"

	startupsystemuser "srmt-admin/internal/lib/admin/startup-system-user"
)

// cachedSystemUser resolves the system user id once (lazily, on first Run) and
// caches it. EnsureSystemUser is idempotent, so resolving lazily keeps the id
// out of the Wire graph — it is a runtime value, not a build-time one.
type cachedSystemUser struct {
	creator startupsystemuser.SystemUserCreator
	log     *slog.Logger

	mu     sync.Mutex
	id     int64
	loaded bool
}

// NewCachedSystemUser builds a SystemUserProvider backed by EnsureSystemUser.
func NewCachedSystemUser(creator startupsystemuser.SystemUserCreator, log *slog.Logger) SystemUserProvider {
	return &cachedSystemUser{creator: creator, log: log}
}

func (c *cachedSystemUser) SystemUserID(ctx context.Context) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.loaded {
		return c.id, nil
	}
	id, err := startupsystemuser.EnsureSystemUser(ctx, c.log, c.creator)
	if err != nil {
		return 0, err
	}
	c.id = id
	c.loaded = true
	return id, nil
}
