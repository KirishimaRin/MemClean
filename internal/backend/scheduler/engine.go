// Package scheduler runs one automatic-clean worker against a validated config.
package scheduler

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/store"
)

// ErrBusy means another cleanup owns the service. The worker can try again.
var ErrBusy = errors.New("another cleanup is running")

// These outcomes already have a per-region clean report. Keep them out of
// the generic error channel while preventing a false successful latch.
var (
	ErrDenied = errors.New("all cleanup operations denied")
	ErrFailed = errors.New("no cleanup operation succeeded")
)

const pollInterval = time.Second
const denialLimit = 2

type Hooks struct {
	Suppress func() (bool, error)
	Changed  func(reason string)
}

type AutoCleanStatus struct {
	PausedUntil          time.Time `json:"pausedUntil"`
	PermissionPaused     bool      `json:"permissionPaused"`
	FullscreenSuppressed bool      `json:"fullscreenSuppressed"`
}

type Engine struct {
	sample  func() (memory.Stats, error)
	clean   func(string, memory.Region) error
	onError func(error)
	hooks   Hooks

	wake chan struct{}
	done chan struct{}
	stop chan struct{}

	mu           sync.Mutex
	cfg          store.Config
	version      uint64
	nextPoll     time.Time
	lastClean    time.Time
	intervalBase time.Time
	retryAt      time.Time
	latched      bool
	sampleFailed bool
	probeFailed  bool
	denials      int
	status       AutoCleanStatus
	closed       bool
}

// New starts the worker. All callbacks are serial and run outside the engine
// lock. Callbacks can call Update and Cleaned; Close waits for the worker and
// must be called from another goroutine. onError is optional.
func New(cfg store.Config, sample func() (memory.Stats, error), clean func(string, memory.Region) error, onError func(error)) *Engine {
	return NewWithHooks(cfg, sample, clean, onError, Hooks{})
}

// NewWithHooks shares the worker and timer with New. Changed runs outside the
// mutex on the thread that changed state and may query AutoCleanStatus.
func NewWithHooks(cfg store.Config, sample func() (memory.Stats, error), clean func(string, memory.Region) error, onError func(error), hooks Hooks) *Engine {
	e := &Engine{sample: sample, clean: clean, onError: onError,
		hooks: hooks,
		wake:  make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		cfg: cfg, intervalBase: time.Now(), nextPoll: time.Now().Add(pollInterval)}
	go e.run()
	return e
}

func (e *Engine) AutoCleanStatus() AutoCleanStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

func (e *Engine) changed(reason string) {
	if e.hooks.Changed != nil {
		e.hooks.Changed(reason)
	}
}

func (e *Engine) invalidateLocked() {
	e.version++
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Timed pauses and a permission block are independent. Neither is persisted.
func (e *Engine) PauseAutoClean(minutes int) error {
	if minutes < 1 || minutes > 1440 {
		return errors.New("pause minutes must be 1..1440")
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("automatic cleanup stopped")
	}
	e.status.PausedUntil = time.Now().Add(time.Duration(minutes) * time.Minute)
	e.status.FullscreenSuppressed = false
	e.invalidateLocked()
	e.mu.Unlock()
	e.changed("paused")
	return nil
}

func (e *Engine) ResumeAutoClean() {
	e.mu.Lock()
	if e.closed || e.status.PausedUntil.IsZero() {
		e.mu.Unlock()
		return
	}
	e.status.PausedUntil = time.Time{}
	e.invalidateLocked()
	e.mu.Unlock()
	e.changed("resumed")
}

func (e *Engine) resetFailuresLocked() bool {
	changed := e.status.PermissionPaused || e.status.FullscreenSuppressed
	e.denials, e.status.PermissionPaused, e.status.FullscreenSuppressed = 0, false, false
	e.retryAt = time.Time{}
	return changed
}

// Update applies persisted settings. Changing the interval starts a new
// interval from now. Changing only the selected regions preserves its deadline.
func (e *Engine) Update(cfg store.Config) {
	e.mu.Lock()
	old, next := e.cfg.Auto, cfg.Auto
	if e.closed || (old == next && e.cfg.Regions == cfg.Regions && e.denials == 0) {
		e.mu.Unlock()
		return
	}
	now := time.Now()
	if old.IntervalEnabled != next.IntervalEnabled || old.IntervalMinutes != next.IntervalMinutes {
		e.intervalBase = now
	}
	if old.ThresholdEnabled != next.ThresholdEnabled || old.ThresholdPercent != next.ThresholdPercent {
		e.latched = false
		e.sampleFailed = false
	}
	e.cfg, e.nextPoll = cfg, now
	reset := e.resetFailuresLocked()
	e.invalidateLocked()
	e.mu.Unlock()
	if reset {
		e.changed("config_updated")
	}
}

// Cleaned anchors the interval and cooldown to the end of a manual operation.
func (e *Engine) Cleaned() {
	e.mu.Lock()
	e.lastClean = time.Now()
	e.intervalBase = e.lastClean
	reset := e.resetFailuresLocked()
	e.invalidateLocked()
	e.mu.Unlock()
	if reset {
		e.changed("manual_clean")
	}
}

// Close prevents new work and waits for an in-flight callback to finish.
func (e *Engine) Close() {
	e.mu.Lock()
	if !e.closed {
		e.closed = true
		close(e.stop)
	}
	e.mu.Unlock()
	<-e.done
}

func (e *Engine) run() {
	defer close(e.done)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		var tick <-chan time.Time
		if delay, enabled := e.delay(); enabled {
			timer.Reset(delay)
			tick = timer.C
		} else {
			timer.Stop()
		}
		select {
		case <-e.stop:
			return
		case <-e.wake:
		case <-tick:
			e.evaluate()
		}
	}
}

// allowedIn is called with mu held. On busy, delay the retry even if the
// interval is already overdue. A completed attempt also starts the cooldown.
func (e *Engine) allowedIn(now time.Time) time.Duration {
	cooldownEnd := e.lastClean.Add(time.Duration(e.cfg.Auto.CooldownSeconds) * time.Second)
	return max(e.retryAt.Sub(now), cooldownEnd.Sub(now))
}

func (e *Engine) intervalDue() time.Time {
	return e.intervalBase.Add(time.Duration(e.cfg.Auto.IntervalMinutes) * time.Minute)
}

func (e *Engine) delay() (time.Duration, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, now := e.cfg.Auto, time.Now()
	if e.closed {
		return 0, false
	}
	if !e.status.PausedUntil.IsZero() {
		return max(0, e.status.PausedUntil.Sub(now)), true
	}
	if e.status.PermissionPaused || (!a.IntervalEnabled && !a.ThresholdEnabled) {
		return 0, false
	}
	next := e.nextPoll.Sub(now)
	if a.IntervalEnabled {
		interval := max(e.intervalDue().Sub(now), e.allowedIn(now))
		if !a.ThresholdEnabled || interval < next {
			next = interval
		}
	}
	return max(0, next), true
}

func (e *Engine) evaluate() {
	e.mu.Lock()
	cfg, version, now := e.cfg, e.version, time.Now()
	if e.closed || now.Before(e.status.PausedUntil) {
		e.mu.Unlock()
		return
	}
	if !e.status.PausedUntil.IsZero() {
		e.status.PausedUntil = time.Time{}
		e.mu.Unlock()
		e.changed("expired")
		return // recalculate deadlines on the next iteration
	}
	if e.status.PermissionPaused {
		e.mu.Unlock()
		return
	}
	sampling := cfg.Auto.ThresholdEnabled && !now.Before(e.nextPoll)
	if sampling {
		e.nextPoll = now.Add(pollInterval)
	}
	e.mu.Unlock()

	var stats memory.Stats
	var sampleErr error
	if sampling {
		stats, sampleErr = e.sample()
	}
	e.mu.Lock()
	if e.closed || e.version != version {
		e.mu.Unlock()
		return
	}
	reportFailure := sampling && sampleErr != nil && !e.sampleFailed
	if sampling {
		e.sampleFailed = sampleErr != nil
	}
	validSample := sampling && sampleErr == nil
	percent, threshold := stats.Physical.Percent, float64(cfg.Auto.ThresholdPercent)
	if validSample && percent <= max(0, threshold-2) {
		e.latched = false
	}
	now = time.Now()
	var trigger string
	if e.allowedIn(now) <= 0 {
		switch {
		case validSample && percent >= threshold && !e.latched:
			trigger = "threshold"
		case cfg.Auto.IntervalEnabled && !now.Before(e.intervalDue()):
			trigger = "interval"
		}
	}
	e.mu.Unlock()
	if reportFailure && e.onError != nil {
		e.onError(fmt.Errorf("auto threshold sample: %w", sampleErr))
	}
	if trigger != "" && e.mayRun(version, cfg.Auto.PauseOnFullscreen) {
		err := e.clean(trigger, cfg.Regions)
		e.finishAttempt(version, trigger, err)
	}
}

func (e *Engine) mayRun(version uint64, check bool) bool {
	var suppressed bool
	var err error
	if check && e.hooks.Suppress != nil {
		suppressed, err = e.hooks.Suppress()
	}
	e.mu.Lock()
	// A pause, config update, or manual clean during the native call wins.
	if e.closed || e.version != version {
		e.mu.Unlock()
		return false
	}
	reportErr := err != nil && !e.probeFailed
	e.probeFailed = err != nil
	changed := e.status.FullscreenSuppressed != suppressed
	e.status.FullscreenSuppressed = suppressed
	if suppressed {
		now := time.Now()
		if e.cfg.Auto.IntervalEnabled && !now.Before(e.intervalDue()) {
			e.intervalBase = now // skip this interval instead of catching up
		}
		// Sustained pressure must not poll Shell once per second.
		e.retryAt = now.Add(30 * time.Second)
	}
	e.mu.Unlock()
	if reportErr && e.onError != nil {
		e.onError(fmt.Errorf("auto notification state: %w", err))
	}
	if changed {
		if suppressed {
			e.changed("fullscreen")
		} else {
			e.changed("fullscreen_cleared")
		}
	}
	if suppressed {
		return false
	}
	if changed || reportErr {
		e.mu.Lock()
		defer e.mu.Unlock()
		return !e.closed && e.version == version
	}
	return true
}

func (e *Engine) finishAttempt(version uint64, trigger string, err error) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	end := time.Now()
	if errors.Is(err, ErrBusy) {
		e.retryAt = end.Add(pollInterval)
		e.mu.Unlock()
		return
	}
	// Even if a pause or settings change invalidated the original decision,
	// the batch ran. Preserve its cooldown without applying its outcome to
	// a different rule or restoring a permission block the user just reset.
	e.intervalBase, e.lastClean = end, end
	if e.version != version {
		e.mu.Unlock()
		return
	}
	if err == nil && trigger == "threshold" {
		e.latched = true
	}
	if errors.Is(err, ErrDenied) {
		e.denials++
	} else {
		e.denials = 0
	}
	blocked := e.denials >= denialLimit
	e.status.PermissionPaused = blocked
	e.mu.Unlock()
	if blocked {
		e.changed("permission_denied")
	}
	if err != nil && !errors.Is(err, ErrDenied) && !errors.Is(err, ErrFailed) && e.onError != nil {
		e.onError(fmt.Errorf("auto %s cleanup: %w", trigger, err))
	}
}
