package ui

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// MockService is a fully functional in-memory BackendService adapter so the
// frontend can be developed, previewed, and tested before Phase 2 wiring.
type MockService struct {
	mu         sync.Mutex
	settings   Settings
	privilege  PrivilegeStatus
	autoStatus AutoCleanStatus
	recoveries []RecoveryNotice
	dataDir    string
	logs       []CleanLogEntry
	nextLogID  int64
	tick       int
	physTotal  uint64
	physUsed   uint64
	pageTotal  uint64
	pageUsed   uint64
	cacheTotal uint64
	cacheUsed  uint64
	elevateErr error
}

// NewMockService constructs a realistic 32 GiB workstation mock backend.
func NewMockService(isAdmin bool) *MockService {
	const gib = uint64(1024 * 1024 * 1024)
	missing := []string(nil)
	integrity := "High (Administrator)"
	if !isAdmin {
		missing = []string{"SeProfileSingleProcessPrivilege", "SeIncreaseQuotaPrivilege"}
		integrity = "Medium (Standard User)"
	}
	return &MockService{
		settings: DefaultSettings(),
		privilege: PrivilegeStatus{
			IsAdmin:           isAdmin,
			CanElevate:        !isAdmin,
			MissingPrivileges: missing,
			ProcessIntegrity:  integrity,
		},
		nextLogID:  1,
		physTotal:  32 * gib,
		physUsed:   21*gib + 450*1024*1024,
		pageTotal:  36 * gib,
		pageUsed:   14*gib + 900*1024*1024,
		cacheTotal: 6 * gib,
		cacheUsed:  2*gib + 300*1024*1024,
	}
}

func (m *MockService) GetMemorySnapshot(_ context.Context) (MemorySnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.tick++
	// Gentle realistic drift so live UI meters feel alive.
	delta := int64(math.Sin(float64(m.tick)*0.35) * float64(180*1024*1024))
	m.physUsed = clampUint64Delta(m.physUsed, delta, 4*1024*1024*1024, m.physTotal-512*1024*1024)
	m.pageUsed = clampUint64Delta(m.pageUsed, delta/2, 2*1024*1024*1024, m.pageTotal-512*1024*1024)
	m.cacheUsed = clampUint64Delta(m.cacheUsed, delta/3, 256*1024*1024, m.cacheTotal-128*1024*1024)

	return m.snapshotLocked(), nil
}

func (m *MockService) snapshotLocked() MemorySnapshot {
	return MemorySnapshot{
		Timestamp:        time.Now(),
		Physical:         makeUsage(m.physTotal, m.physUsed),
		PageFile:         makeUsage(m.pageTotal, m.pageUsed),
		SystemWorkingSet: WorkingSetStats{CurrentBytes: m.cacheUsed, PeakBytes: m.cacheTotal},
		SystemCache:      makeUsage(m.cacheTotal, m.cacheUsed),
	}
}

func (m *MockService) CleanMemory(_ context.Context, req CleanRequest) (CleanResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if req.Regions == 0 {
		return CleanResult{}, errors.New("no cleaning regions selected")
	}

	start := time.Now()
	before := m.snapshotLocked()

	count := req.Regions.Count()
	if count == 0 {
		count = 1
	}

	// Simulate realistic memory reclamation proportional to selected regions.
	factor := 0.08 + float64(count)*0.025
	var denied RegionMask
	var requiresElevation bool
	var partialErrors []string
	if !m.privilege.IsAdmin {
		factor *= 0.25
		denied = req.Regions
		requiresElevation = true
		partialErrors = append(partialErrors, "elevated privileges required for kernel standby/modified lists")
	}

	reclaimPhys := uint64(float64(m.physUsed) * factor)
	minFloor := uint64(6 * 1024 * 1024 * 1024)
	if m.physUsed > minFloor {
		if m.physUsed-reclaimPhys < minFloor {
			reclaimPhys = m.physUsed - minFloor
		}
		m.physUsed -= reclaimPhys
	} else {
		reclaimPhys = 0
	}

	reclaimCache := uint64(float64(m.cacheUsed) * factor * 1.4)
	if reclaimCache < m.cacheUsed {
		m.cacheUsed -= reclaimCache
	}
	reclaimPage := reclaimPhys / 3
	if reclaimPage < m.pageUsed {
		m.pageUsed -= reclaimPage
	}

	after := m.snapshotLocked()
	var released uint64
	if before.Physical.Used > after.Physical.Used {
		released = before.Physical.Used - after.Physical.Used
	}

	outcome := OutcomeSucceeded
	if len(partialErrors) > 0 {
		if released > 0 {
			outcome = OutcomePartial
		} else if denied != 0 {
			outcome = OutcomeDenied
		} else {
			outcome = OutcomeFailed
		}
	}

	res := CleanResult{
		Outcome:              outcome,
		Timestamp:            time.Now(),
		Source:               req.Source,
		Regions:              req.Regions,
		RequiresElevation:    requiresElevation,
		DeniedRegions:        denied,
		AdminRequiredRegions: denied,
		Before:               before,
		After:                after,
		ReleasedBytes:        released,
		Duration:             time.Since(start) + 18*time.Millisecond,
		PartialErrors:        partialErrors,
	}

	if m.settings.Logging {
		msg := ""
		if len(partialErrors) > 0 {
			msg = partialErrors[0]
		}
		entry := CleanLogEntry{
			ID:            m.nextLogID,
			Outcome:       outcome,
			Timestamp:     res.Timestamp,
			Source:        req.Source,
			Regions:       req.Regions,
			BeforePercent: before.Physical.Percent,
			AfterPercent:  after.Physical.Percent,
			ReleasedBytes: released,
			Success:       len(partialErrors) == 0,
			Message:       msg,
		}
		m.nextLogID++
		m.logs = append([]CleanLogEntry{entry}, m.logs...)
		if len(m.logs) > 200 {
			m.logs = m.logs[:200]
		}
	}

	return res, nil
}

func (m *MockService) LoadSettings(_ context.Context) (Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings, nil
}

func (m *MockService) SaveSettings(_ context.Context, cfg Settings) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings = cfg
	return nil
}

func (m *MockService) ResetSettings(_ context.Context) (Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings = DefaultSettings()
	return m.settings, nil
}

func (m *MockService) GetPrivilegeStatus(_ context.Context) PrivilegeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.privilege
}

func (m *MockService) RequestElevation(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.elevateErr != nil {
		return m.elevateErr
	}
	m.privilege.IsAdmin = true
	m.privilege.CanElevate = false
	m.privilege.MissingPrivileges = nil
	m.privilege.ProcessIntegrity = "High (Administrator)"
	return nil
}

func (m *MockService) GetStartupOptions(_ context.Context) (StartupOptions, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return StartupOptions{
		AutoStart: m.settings.General.LoadOnStartup,
		SkipUAC:   m.settings.General.SkipUAC,
	}, nil
}

func (m *MockService) RefreshStartupOptions(ctx context.Context) (StartupOptions, error) {
	return m.GetStartupOptions(ctx)
}

func (m *MockService) SetStartupEnabled(_ context.Context, enabled bool, skipUAC bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings.General.LoadOnStartup = enabled
	m.settings.General.SkipUAC = skipUAC
	m.privilege.StartupTaskActive = enabled && skipUAC
	return nil
}

func (m *MockService) GetLogs(_ context.Context, limit int) ([]CleanLogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 || limit > len(m.logs) {
		limit = len(m.logs)
	}
	out := make([]CleanLogEntry, limit)
	copy(out, m.logs[:limit])
	return out, nil
}

func (m *MockService) ClearLogs(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs = nil
	return nil
}

func (m *MockService) AutoCleanStatus() AutoCleanStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.autoStatus
}

func (m *MockService) PauseAutoClean(minutes int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if minutes <= 0 {
		minutes = 15
	}
	m.autoStatus.PausedUntil = time.Now().Add(time.Duration(minutes) * time.Minute)
	return nil
}

func (m *MockService) ResumeAutoClean() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.autoStatus.PausedUntil = time.Time{}
	m.autoStatus.PermissionPaused = false
	return nil
}

func (m *MockService) RecoveryNotices() []RecoveryNotice {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RecoveryNotice, len(m.recoveries))
	copy(out, m.recoveries)
	return out
}

func (m *MockService) DataDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dataDir
}

func (m *MockService) TopProcesses(_ context.Context, limit int) ([]ProcessMemory, error) {
	all := []ProcessMemory{
		{PID: 4120, Name: "msedge.exe", WorkingSetBytes: 1420 * 1024 * 1024, PrivateBytes: 1180 * 1024 * 1024},
		{PID: 8832, Name: "Code.exe", WorkingSetBytes: 980 * 1024 * 1024, PrivateBytes: 860 * 1024 * 1024},
		{PID: 2248, Name: "explorer.exe", WorkingSetBytes: 410 * 1024 * 1024, PrivateBytes: 310 * 1024 * 1024},
		{PID: 5016, Name: "dwm.exe", WorkingSetBytes: 285 * 1024 * 1024, PrivateBytes: 195 * 1024 * 1024},
		{PID: 1094, Name: "SearchHost.exe", WorkingSetBytes: 168 * 1024 * 1024, PrivateBytes: 142 * 1024 * 1024},
	}
	if limit > 0 && limit < len(all) {
		return all[:limit], nil
	}
	return all, nil
}

// SetUsage overrides simulated physical memory usage (useful in unit tests).
func (m *MockService) SetUsage(usedBytes uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.physUsed = usedBytes
}

func makeUsage(total, used uint64) MemoryUsage {
	if total == 0 {
		return MemoryUsage{}
	}
	if used > total {
		used = total
	}
	return MemoryUsage{
		Total:     total,
		Used:      used,
		Available: total - used,
		Percent:   float64(used) * 100.0 / float64(total),
	}
}

func clampUint64Delta(cur uint64, delta int64, lo, hi uint64) uint64 {
	var next uint64
	if delta < 0 {
		sub := uint64(-delta)
		if sub >= cur {
			next = lo
		} else {
			next = cur - sub
		}
	} else {
		next = cur + uint64(delta)
	}
	if next < lo {
		return lo
	}
	if next > hi {
		return hi
	}
	return next
}
