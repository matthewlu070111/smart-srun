package application

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
	"github.com/matthewlu070111/smart-srun/core/internal/policy/faketime"
	"github.com/matthewlu070111/smart-srun/core/internal/wifi"
)

// H5 -- A refused submission must not cause nextWake to return now (0ns spin).
func TestRefusedSubmissionBacksOffNextWakeInsteadOfSpinning(t *testing.T) {
	settings := maintainWorld()
	settings.cfg.Checks.IntervalSeconds = 3600
	clock := faketime.New(time.Date(2026, 3, 5, 10, 0, 0, 0, domain.Beijing))
	loop, rec := maintainerFor(t, settings, clock)
	rec.refuse = domain.Errorf(domain.CodeBusy, "更新正在进行")

	now := clock.Now()
	wake := loop.tick(t.Context(), now)
	if wait := wake.Sub(now); wait <= 0 || wait > 5*time.Second {
		t.Fatalf("first refused submission retries in %v, want a short delay", wait)
	}
	rec.refuse = nil
	clock.Advance(wake.Sub(now))
	loop.tick(t.Context(), clock.Now())
	if len(rec.submitted) != 1 {
		t.Fatal("initial maintenance did not resume after a temporary refusal")
	}

	loop.apply(finished(rec, 0, StateSucceeded), clock.Now())
	clock.Advance(time.Hour)
	rec.refuse = domain.Errorf(domain.CodeBusy, "更新正在进行")
	if wait := loop.tick(t.Context(), clock.Now()).Sub(clock.Now()); wait <= 0 || wait > 5*time.Second {
		t.Fatalf("refused scheduled submission retries in %v, want a short delay", wait)
	}
}

// H6 -- AuthRejected pauses automatic retries until config revision changes or
// a manual login succeeds.
func TestAuthRejectedStopsAutomaticRetriesUntilConfigOrManualLogin(t *testing.T) {
	for _, kind := range []Kind{KindLogin, KindRelogin} {
		t.Run(string(kind), func(t *testing.T) {
			testMaintenanceRecovery(t, kind)
		})
	}
}

func testMaintenanceRecovery(t *testing.T, kind Kind) {
	settings := maintainWorld()
	settings.cfg.Revision = settings.revision
	clock := faketime.New(time.Date(2026, 3, 5, 10, 0, 0, 0, domain.Beijing))
	loop, rec := maintainerFor(t, settings, clock)
	deliver := func(action Action) {
		loop.Observe(action)
		for _, result := range loop.takeResults() {
			loop.apply(result, clock.Now())
		}
	}

	loop.tick(t.Context(), clock.Now())
	if len(rec.submitted) != 1 {
		t.Fatalf("submitted = %d, want 1", len(rec.submitted))
	}
	deliver(Action{
		ID:      formatID(1),
		Request: rec.submitted[0],
		State:   StateFailed,
		Code:    domain.CodeAuthRejected,
		EndedAt: clock.Now(),
	})

	// Even after hours pass, maintenance must not hammer the gateway again.
	request := Request{Kind: kind, AccountID: "c1", CheckRevision: true, ConfigRevision: settings.revision}
	deliver(Action{ID: "failed", Request: request, State: StateFailed})
	stale := request
	stale.ConfigRevision--
	deliver(Action{ID: "stale", Request: stale, State: StateSucceeded})
	clock.Advance(2 * time.Hour)
	loop.tick(t.Context(), clock.Now())
	if len(rec.submitted) != 1 {
		t.Fatalf("submitted = %d after AuthRejected, want 1 (no auto retry)", len(rec.submitted))
	}

	// A manual login succeeding clears the rejected flag and resumes maintenance.
	deliver(Action{ID: "manual-1", Request: request, State: StateSucceeded})
	clock.Advance(2 * time.Minute)
	loop.tick(t.Context(), clock.Now())
	if len(rec.submitted) != 2 {
		t.Fatalf("submitted = %d after manual login recovery, want 2", len(rec.submitted))
	}
}

// H11 -- A manual campus switch during quiet hours that commits a selection
// revision bump must preserve sweep completion instead of immediately forcing
// logout on the newly chosen account.
func TestManualCampusSwitchInQuietHoursWithRevisionBumpPreservesSweep(t *testing.T) {
	settings := maintainWorld()
	settings.cfg.Revision = 1
	settings.revision = 1
	settings.cfg.Quiet = domain.QuietConfig{
		Enabled:     true,
		Start:       at(t, "23:00"),
		End:         at(t, "06:00"),
		ForceLogout: true,
	}
	settings.cfg.CampusAccounts = append(settings.cfg.CampusAccounts, domain.CampusAccount{
		ID: "c2", Label: "备用", UserID: "b", Password: "p",
		AccessMode: domain.AccessModeWired, WiredIface: "wan2",
		BaseURL: "http://192.0.2.2", ACID: "1",
	})
	clock := faketime.New(time.Date(2026, 3, 5, 23, 30, 0, 0, domain.Beijing))
	loop, rec := maintainerFor(t, settings, clock)

	// Simulate manual switch to c2 committing revision 1 -> 2.
	settings.cfg.Selection.ActiveCampusID = "c2"
	settings.cfg.Revision = 2
	settings.revision = 2
	loop.apply(Action{
		ID: "sw-1",
		Request: Request{
			Kind:           KindSwitchCampus,
			AccountID:      "c2",
			CheckRevision:  true,
			ConfigRevision: 1,
		},
		State:     StateSucceeded,
		StartedAt: clock.Now(),
		EndedAt:   clock.Now(),
	}, clock.Now())

	loop.tick(t.Context(), clock.Now())
	for _, req := range rec.submitted {
		if req.Kind == KindForcedLogout && req.AccountID == "c2" {
			t.Fatal("manual campus switch during quiet hours was immediately force-logged out")
		}
	}
}

// H7 -- KindRelogin must explicitly call gateway Logout before logging in when
// an existing online session is present.
func TestReloginExplicitlyLogsOutBeforeReauthenticating(t *testing.T) {
	p := newPortal(t)
	// After logout drops the session and srun_portal re-authenticates, the
	// post-login verification query observes the new session online.
	p.onlineAfter = func(count int) {
		if count >= 2 {
			p.onlineBody = `{"error":"ok","user_name":"2020123456","online_ip":"10.0.0.77"}`
		}
	}
	binder := &fakeBinder{}
	worker, _ := workerFor(t, p, binder)

	outcome := worker.Run(t.Context(), Action{
		ID: "relogin-1",
		Request: Request{
			Kind:           KindRelogin,
			AccountID:      "c1",
			ConfigRevision: 7,
		},
	}, func(Phase) {})
	if outcome.State != StateSucceeded {
		t.Fatalf("relogin outcome = %+v, want StateSucceeded", outcome)
	}
	seen := p.seen()
	logoutIdx := slices.Index(seen, logoutPath)
	loginIdx := slices.Index(seen, portalPath)
	if logoutIdx < 0 {
		t.Fatalf("relogin never called %s; requests = %v", logoutPath, seen)
	}
	if loginIdx < 0 || logoutIdx > loginIdx {
		t.Fatalf("expected logout before login; requests = %v", seen)
	}
}

// M3 -- Transport failure during login must project AuthUnknown and
// ConnectivityUnknown rather than AuthAuthenticating / PortalReachable.
func TestLoginTransportFailureProjectsUnknownAuthAndConnectivity(t *testing.T) {
	p := newPortal(t)
	p.server.Close() // refuse connections immediately
	binder := &fakeBinder{}
	worker, _ := workerFor(t, p, binder)

	outcome := worker.Run(t.Context(), Action{
		ID: "login-1",
		Request: Request{
			Kind:           KindLogin,
			AccountID:      "c1",
			ConfigRevision: 7,
		},
	}, func(Phase) {})
	if outcome.State != StateFailed {
		t.Fatalf("state = %s, want failed", outcome.State)
	}
	if outcome.Observation == nil {
		t.Fatal("expected observation")
	}
	if outcome.Observation.Auth != domain.AuthUnknown {
		t.Errorf("Auth = %s, want Unknown", outcome.Observation.Auth)
	}
	if outcome.Observation.Connectivity != domain.ConnectivityUnknown {
		t.Errorf("Connectivity = %s, want Unknown", outcome.Observation.Connectivity)
	}
}

// M13 -- Unbound systemFallback must not credit a secondary wired account or
// a wired account when a hotspot association is active.
func TestSystemFallbackSkippedForSecondaryLineAndActiveHotspot(t *testing.T) {
	p := newPortal(t)
	binder := &fakeBinder{}
	worker, _ := workerFor(t, p, binder)
	worker.systemProbe = &http.Client{}
	settings := worker.settings.(*fakeSettings)
	settings.cfg.Selection.ActiveCampusID = "c-other"

	att := &attempt{
		account: settings.cfg.CampusAccounts[0],
		kind:    KindMaintain,
	}
	if ok, reason := worker.systemFallback(t.Context(), att); ok || reason != fallbackSecondaryLine {
		t.Fatalf("systemFallback(secondary) = %v, %q; want false, %q", ok, reason, fallbackSecondaryLine)
	}

	// Now make c1 active, but associate a hotspot on wireless.
	settings.cfg.Selection.ActiveCampusID = "c1"
	settings.cfg.HotspotProfiles = []domain.HotspotProfile{{ID: "h1", SSID: "PhoneAP", Radio: "radio0"}}
	worker.wireless = &fakeWireless{
		association: wifi.Association{SSID: "PhoneAP", BSSID: "aa:bb:cc:dd:ee:ff", HasIPv4: true},
	}
	if ok, reason := worker.systemFallback(t.Context(), att); ok || reason != fallbackActiveHotspot {
		t.Fatalf("systemFallback(active hotspot) = %v, %q; want false, %q", ok, reason, fallbackActiveHotspot)
	}
}
