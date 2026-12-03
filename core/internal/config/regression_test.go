package config

import (
	"strings"
	"testing"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// H1 -- Account and hotspot IDs must only use safe identifier characters so
// crafted backups cannot inject HTML/JS quotes or traversal segments.
func TestValidateRejectsUnsafeAccountAndHotspotIDs(t *testing.T) {
	for _, bad := range []string{
		`c1');alert(1);//`,
		`c1" onclick="x`,
		`<script>`,
		`has space`,
		`..`,
		`.`,
		`a/b`,
	} {
		acc := wiredAccount(bad)
		cfg := configWith(func(c *domain.Config) {
			c.CampusAccounts = []domain.CampusAccount{acc}
		})
		requireField(t, Validate(cfg), "campus_accounts[0].id")

		cfgH := configWith(func(c *domain.Config) {
			c.HotspotProfiles = []domain.HotspotProfile{{ID: bad, SSID: "AP", Encryption: "none"}}
		})
		requireField(t, Validate(cfgH), "hotspot_profiles[0].id")
	}
}

// M7 -- Decode must reject case-insensitive JSON field aliases so "Enabled"
// and "enabled" cannot shadow one another.
func TestDecodeRejectsCaseInsensitiveFieldAliases(t *testing.T) {
	for _, raw := range []string{
		`{"schema_version":2,"Enabled":true}`,
		`{"schema_version":2,"enabled":true,"Enabled":false}`,
		`{"schema_version":2,"campus_accounts":[{"ID":"c1","user_id":"20240001"}]}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("Decode accepted case-aliased JSON: %s", raw)
		} else if code, _ := domain.CodeOf(err); code != domain.CodeInvalidConfig {
			t.Errorf("code = %s, want InvalidConfig for %s", code, raw)
		}
	}
}

// Low -- Malformed braces in login.info_prefix and space-joined legacy keys.
func TestValidateRejectsStrayBracesInInfoPrefixAndSpaceJoinedLegacyKeys(t *testing.T) {
	acc := wiredAccount("c1")
	acc.Login.InfoPrefix = "SR{BX1}"
	cfg := configWith(func(c *domain.Config) {
		c.CampusAccounts = []domain.CampusAccount{acc}
	})
	requireField(t, Validate(cfg), "campus_accounts[0].login.info_prefix")

	// Well-formed braced prefix remains accepted.
	acc.Login.InfoPrefix = "{SRBX1}"
	cfg = configWith(func(c *domain.Config) {
		c.CampusAccounts = []domain.CampusAccount{acc}
	})
	requireValid(t, cfg)

	// Space-joined keys in legacy account map must be rejected.
	if _, err := legacyAccount(map[string]string{"id label": "spoof"}); err == nil {
		t.Fatal("legacyAccount accepted space-joined key 'id label'")
	}

	// Hotspot encryption over MaxNameBytes must be rejected.
	cfgH := configWith(func(c *domain.Config) {
		c.HotspotProfiles = []domain.HotspotProfile{{
			ID:         "h1",
			SSID:       "AP",
			Encryption: strings.Repeat("a", MaxNameBytes+1),
			Key:        "12345678",
		}}
	})
	requireField(t, Validate(cfgH), "hotspot_profiles[0].encryption")
}
