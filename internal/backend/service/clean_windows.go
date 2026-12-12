package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/policy"
	"memclean/internal/backend/scheduler"
	"memclean/internal/backend/store"
)

// Stable reason codes in RegionResult.Error for Status == "denied".
// Reusing this field keeps history readable by older strict JSON decoders.
const (
	ReasonAdminRequired    = "admin_required"
	ReasonPrivilegeNotHeld = "privilege_not_held"
	ReasonAccessDenied     = "access_denied"
)

const (
	OutcomeSucceeded = "succeeded"
	OutcomePartial   = "partial"
	OutcomeDenied    = "denied"
	OutcomeFailed    = "failed"
)

// BatchOutcome also works for historical results, without changing their
// persisted schema. Sampling and logging failures have separate fields.
func BatchOutcome(items []store.RegionResult) string {
	var ok, denied int
	for _, item := range items {
		switch item.Status {
		case "ok", "success":
			ok++
		case "denied":
			denied++
		}
	}
	switch {
	case ok > 0 && ok == len(items):
		return OutcomeSucceeded
	case ok > 0:
		return OutcomePartial
	case denied > 0 && denied == len(items):
		return OutcomeDenied
	default:
		return OutcomeFailed
	}
}

// CleanReport preserves the operation's results even when writing them to disk fails.
type CleanReport struct {
	Outcome           string            `json:"outcome"`
	Result            store.CleanResult `json:"result"`
	RequiresElevation bool              `json:"requiresElevation"`
	HistorySaved      bool              `json:"historySaved"`
	Warning           string            `json:"warning,omitempty"`
}

// Clean runs a batch with the requested mask. Per-region failures are reported in Items.
func (s *BackendService) Clean(ctx context.Context, regions uint32) (CleanReport, error) {
	return s.clean(ctx, memory.Region(regions), "manual")
}

func (s *BackendService) clean(ctx context.Context, mask memory.Region, trigger string) (CleanReport, error) {
	if !s.enter() {
		return CleanReport{}, ErrClosed
	}
	defer s.life.RUnlock()
	if mask == 0 || mask&^memory.All != 0 {
		return CleanReport{}, fmt.Errorf("invalid cleanup region mask %#x", mask)
	}
	if err := ctx.Err(); err != nil {
		return CleanReport{}, err
	}
	if !s.cleanMu.TryLock() {
		return CleanReport{}, scheduler.ErrBusy
	}
	defer s.cleanMu.Unlock()

	start := time.Now()
	result := store.CleanResult{StartedAt: start.UTC(), Trigger: trigger, Regions: mask}
	var err error
	if result.Before, err = s.sample(); err != nil {
		result.BeforeError = err.Error()
	}
	var checked, requiresElevation bool
	var elevationErr error
	policy.Visit(mask, func(r memory.Region) {
		t := time.Now()
		item := store.RegionResult{Region: r}
		switch {
		case ctx.Err() != nil:
			err = ctx.Err()
		case s.ctx.Err() != nil:
			err = context.Canceled
		default:
			err = s.apply(r)
		}
		item.Duration = time.Since(t)
		item.Status = status(err)
		switch item.Status {
		case "ok":
		case "denied":
			if !checked {
				var elevated bool
				elevated, elevationErr = s.elevated()
				requiresElevation = elevationErr == nil && !elevated
				checked = true
			}
			switch {
			case requiresElevation:
				item.Error = ReasonAdminRequired
			case memory.IsMissingPrivilege(err):
				item.Error = ReasonPrivilegeNotHeld
			default:
				item.Error = ReasonAccessDenied
			}
		default:
			item.Error = err.Error()
		}
		result.Items = append(result.Items, item)
	})
	if result.After, err = s.sample(); err != nil {
		result.AfterError = err.Error()
	}
	outcome := BatchOutcome(result.Items)
	if (outcome == OutcomeSucceeded || outcome == OutcomePartial) && result.BeforeError == "" && result.AfterError == "" {
		result.FreedBytes = policy.Released(result.Before, result.After)
	}
	result.Duration = time.Since(start)
	err = s.store.Record(result)
	report := CleanReport{Outcome: outcome, Result: result, RequiresElevation: requiresElevation, HistorySaved: err == nil || errors.Is(err, store.ErrLogWrite)}
	if elevationErr != nil {
		err = errors.Join(err, fmt.Errorf("query process elevation: %w", elevationErr))
	}
	if err != nil {
		report.Warning = err.Error()
	}
	if trigger == "manual" {
		s.engine.Cleaned()
	}
	s.events.publish(Event{Kind: "clean", Report: &report})
	return report, nil
}

func status(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, memory.ErrUnsupported):
		return "unsupported"
	case memory.IsPermission(err):
		return "denied"
	default:
		return "failed"
	}
}
