package activation

import (
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
)

// Add this independent setting to every production and staging control case.
func init() {
	capabilityCases = append(capabilityCases, struct{ key, setting string }{
		"portal-work-delivery", "PORTAL_WORK_DELIVERY_FLAG",
	})
	capabilityCases = append(capabilityCases, struct{ key, setting string }{
		"portal-approved-delivery-record", "PORTAL_APPROVED_DELIVERY_RECORD_FLAG",
	})
}

func TestDeliveryNeedsItsOwnSwitch(t *testing.T) {
	checkWorkSwitch(t, "portal-work-delivery", "PORTAL_WORK_DELIVERY_FLAG")
}

func TestApprovedDeliveryRecordNeedsItsOwnSwitch(t *testing.T) {
	checkWorkSwitch(t, "portal-approved-delivery-record", "PORTAL_APPROVED_DELIVERY_RECORD_FLAG")
}

func checkWorkSwitch(t *testing.T, key, setting string) {
	t.Helper()
	clearCapabilitySettings(t)
	t.Setenv("PORTAL_WORK_QUEUE_FLAG", on)
	t.Setenv("PORTAL_PROJECT_PROGRESS_FLAG", on)
	ctx := t.Context()
	client, _ := productionClient(ctx, t)
	for _, state := range []struct {
		setting string
		want    bool
	}{{"", false}, {on, true}, {off, false}, {on, true}, {"", false}} {
		t.Setenv(setting, state.setting)
		got, err := client.BooleanValue(ctx, key, true, openfeature.NewEvaluationContext("", nil))
		if err != nil || got != state.want {
			t.Fatalf("%s evaluated to %t, want %t (%v)", key, got, state.want, err)
		}
	}
}
