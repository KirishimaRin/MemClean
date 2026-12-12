package service

import (
	"context"
	"errors"
	"time"

	"memclean/internal/backend/store"
	"memclean/internal/backend/system"
)

// TryAutoElevateScheduled is a native startup hook, never an IPC method.
// Call after claiming both instance locks but before Open. Only a positive
// handoff acknowledgement permits the caller to exit. Errors are diagnostic:
// continue ordinary startup, without a dialog or an interactive UAC fallback.
func TryAutoElevateScheduled(ctx context.Context, dataDir string, fromScheduledTask bool) (bool, error) {
	return tryAutoElevate(ctx, dataDir, fromScheduledTask, system.IsElevated, system.RunScheduled)
}

func tryAutoElevate(ctx context.Context, dataDir string, fromTask bool,
	elevated func() (bool, error), run func(context.Context) error) (bool, error) {
	// Task actions do not take arbitrary arguments or override the data path.
	if fromTask || dataDir != "" {
		return false, nil
	}
	dir, err := store.DefaultDir()
	if err != nil {
		return false, err
	}
	armed, err := store.HasSkipUACHint(dir)
	if err != nil || !armed {
		return false, err
	}
	admin, err := elevated()
	if err != nil || admin {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := run(attempt); err != nil {
		// A missing task, moved executable or broken handoff must not add
		// another PowerShell query/timeout to every subsequent cold start.
		return false, errors.Join(err, store.ClearSkipUACHint(dir))
	}
	return true, nil
}
