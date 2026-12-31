package activation

import "testing"

func init() {
	capabilityCases = append(capabilityCases, struct{ key, setting string }{"portal-application-suggestions", "PORTAL_APPLICATION_SUGGESTIONS_FLAG"})
}
func TestApplicationSuggestionsNeedTheirOwnSwitch(t *testing.T) {
	checkWorkSwitch(t, "portal-application-suggestions", "PORTAL_APPLICATION_SUGGESTIONS_FLAG")
}
