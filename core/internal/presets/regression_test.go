package presets

import "testing"

// M20 / Low -- Mixed-case user preset lookup, uppercase URL schemes, and dot
// path segments in SafeID.
func TestMixedCasePresetFindUppercaseSchemeAndSafeIDDots(t *testing.T) {
	schools := []School{{ShortName: "custom-MySchool", Name: "本校", Status: StatusActive}}
	if found, ok := Find(schools, "custom-MySchool"); !ok || found.Name != "本校" {
		t.Fatalf("Find(custom-MySchool) = %+v, %v", found, ok)
	}
	if found, ok := Find(schools, "custom-myschool"); !ok || found.Name != "本校" {
		t.Fatalf("Find(custom-myschool) = %+v, %v", found, ok)
	}
	merged := Merge(schools, []School{{ShortName: "custom-myschool", Name: "更新本校", Status: StatusActive}})
	if len(merged) != 1 || merged[0].Name != "更新本校" {
		t.Fatalf("Merge did not match mixed-case ShortName: %+v", merged)
	}

	if got := NormalizeBaseURL("HTTPS://PORTAL.EDU.CN/srun_portal_pc?ac_id=1"); got != "https://PORTAL.EDU.CN" {
		t.Errorf("NormalizeBaseURL uppercase scheme = %q, want https://PORTAL.EDU.CN", got)
	}
	if got := SafeID("."); got != "" {
		t.Errorf("SafeID('.') = %q, want empty", got)
	}
	if got := SafeID(".."); got != "" {
		t.Errorf("SafeID('..') = %q, want empty", got)
	}
}
