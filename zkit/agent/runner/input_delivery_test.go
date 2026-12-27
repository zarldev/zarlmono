package runner_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
)

func TestDeliveryCapabilityModes(t *testing.T) {
	if !(runner.DeliveryCapability{}).Automatic() {
		t.Fatal("zero capability must preserve automatic delivery")
	}
	if (runner.DeliveryCapability{Mode: runner.DeliveryExplicit}).Automatic() {
		t.Fatal("explicit capability permits automatic delivery")
	}
}
