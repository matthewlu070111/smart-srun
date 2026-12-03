package wifi

import (
	"testing"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// Low -- Target.Satisfied must never report satisfied when Target.Security is
// SecurityUnknown.
func TestTargetWithUnknownSecurityIsNeverSatisfied(t *testing.T) {
	target := Target{
		SSID:     "Campus",
		Security: SecurityUnknown,
		Policy:   domain.APSelectionAuto,
	}
	observed := Association{
		SSID:      "Campus",
		BSSID:     "aa:bb:cc:dd:ee:ff",
		Encrypted: true,
		HasIPv4:   true,
	}
	if target.Satisfied(observed) {
		t.Fatal("Target with SecurityUnknown reported Satisfied=true")
	}
}
