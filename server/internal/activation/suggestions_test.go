package activation

import "testing"

func init() {
	capabilityCases = append(capabilityCases, struct{ key, setting string }{"portal-pace-suggestions", "PORTAL_PACE_SUGGESTIONS_FLAG"})
}
func TestPaceSuggestionsNeedTheirOwnSwitch(t *testing.T) {
	checkWorkSwitch(t, "portal-pace-suggestions", "PORTAL_PACE_SUGGESTIONS_FLAG")
}
