package activation

import "testing"

func init() {
	capabilityCases = append(capabilityCases, struct{ key, setting string }{"portal-pace-automatic", "PORTAL_PACE_AUTOMATIC_FLAG"})
}
func TestAutomaticSuggestionsNeedTheirOwnSwitch(t *testing.T) {
	checkWorkSwitch(t, "portal-pace-automatic", "PORTAL_PACE_AUTOMATIC_FLAG")
}
