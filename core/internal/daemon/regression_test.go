package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/matthewlu070111/smart-srun/core/internal/application"
	"github.com/matthewlu070111/smart-srun/core/internal/domain"
	"github.com/matthewlu070111/smart-srun/core/internal/openwrt"
	"github.com/matthewlu070111/smart-srun/core/internal/policy"
	"github.com/matthewlu070111/smart-srun/core/internal/wireless"
)

type staticSettings struct {
	cfg domain.Config
}

func (s staticSettings) Snapshot() domain.Config { return s.cfg }
func (s staticSettings) Revision() uint64        { return s.cfg.Revision }

// H12 -- deviceWireless.changesFor must honour configured STAIface instead of
// hardcoding "wwan".
func TestChangesForHonorsConfiguredSTAIface(t *testing.T) {
	dev := newDevice()
	dev.answer("wireless.radio0=wifi-device\n", "uci", "show", "wireless")
	w := newDeviceWireless(wirelessOptions{
		Adapter:  openwrt.NewAdapter(dev),
		Paths:    wireless.Paths{Dir: t.TempDir()},
		Settings: staticSettings{cfg: domain.Config{STAIface: "sta_uplink"}},
		Clock:    policy.SystemClock{},
	})

	changes, err := w.changesFor(t.Context(), "jxnu_sta_radio0", application.WirelessPlan{
		Radio:      "radio0",
		SSID:       "CampusWiFi",
		Encryption: "none",
	})
	if err != nil {
		t.Fatalf("changesFor: %v", err)
	}
	found := false
	for _, change := range changes {
		if change.Key.Option == "network" {
			found = true
			if change.Text != "sta_uplink" {
				t.Errorf("network option = %q, want sta_uplink", change.Text)
			}
		}
	}
	if !found {
		t.Fatal("missing network option change")
	}
}

// M19 -- clearSocket must refuse to unlink a non-socket regular file, and
// EnsureRuntimeDir must refuse a symlinked runtime path.
func TestClearSocketRefusesRegularFileAndEnsureRuntimeDirRefusesSymlink(t *testing.T) {
	paths := tempPaths(t)
	if err := EnsureRuntimeDir(paths); err != nil {
		t.Fatalf("EnsureRuntimeDir: %v", err)
	}
	if err := os.WriteFile(paths.Socket(), []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	lifecycle := Lifecycle{Paths: paths}
	if err := lifecycle.clearSocket(); err == nil {
		t.Fatal("clearSocket unlinked a regular file")
	}
	if _, err := os.Lstat(paths.Socket()); err != nil {
		t.Fatalf("regular file at socket path was removed: %v", err)
	}

	// Symlink runtime path must be rejected before Chmod.
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := EnsureRuntimeDir(Paths{Runtime: linkDir, Config: paths.Config}); err == nil {
		t.Fatal("EnsureRuntimeDir accepted a symlink")
	}
}
