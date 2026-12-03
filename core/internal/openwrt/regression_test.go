package openwrt

import "testing"

// H13 -- Real OpenWrt /etc/config/firewall files may contain section or option
// names longer than 32 bytes or hyphenated section names.
func TestParseUCIExportAcceptsLongAndHyphenatedIdentifiers(t *testing.T) {
	input := "package firewall\n" +
		"config rule 'allow_ipv6_nd_neighbor_solicitation_custom'\n" +
		"\toption name 'Allow-ND'\n" +
		"\toption very_long_custom_firewall_option_name_over_32_bytes '1'\n" +
		"config zone 'wan-custom'\n" +
		"\toption name 'wan'\n" +
		"\tlist network 'wan'\n"
	cfg, err := ParseUCIExport("firewall", []byte(input))
	if err != nil {
		t.Fatalf("ParseUCIExport rejected valid long/hyphenated UCI names: %v", err)
	}
	sec, ok := cfg.Section("allow_ipv6_nd_neighbor_solicitation_custom")
	if !ok || sec.Get("very_long_custom_firewall_option_name_over_32_bytes") != "1" {
		t.Fatalf("long section/option missing: %+v", sec)
	}
	zone, ok := cfg.Section("wan-custom")
	if !ok || zone.Get("name") != "wan" {
		t.Fatalf("hyphenated section missing: %+v", zone)
	}
}

// Low -- `uci del_list pkg.sec.opt='val'` emits `-pkg.sec.opt='val'` in `uci changes`,
// which must be classified as UCIChangeDelete with the leading '-' stripped.
func TestParseUCIChangesClassifiesDelListAsDelete(t *testing.T) {
	changes, err := ParseUCIChanges([]byte("-firewall.wan.network='wwan'\n"))
	if err != nil {
		t.Fatalf("ParseUCIChanges: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("len = %d, want 1", len(changes))
	}
	if changes[0].Kind != UCIChangeDelete || changes[0].Key != "firewall.wan.network" || changes[0].Value != "wwan" {
		t.Fatalf("change = %+v, want Delete firewall.wan.network=wwan", changes[0])
	}
}
