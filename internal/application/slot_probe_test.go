package application_test

import (
	"net/http"
	"testing"
)

func TestProbeSlotSemantics(t *testing.T) {
	gateway, _, _, _ := newQuotaFixture(t, 1, 0, func(w http.ResponseWriter, r *http.Request) {})
	if !gateway.AcquireSlotForTest("up") {
		t.Fatal("first acquire rejected")
	}
	if gateway.AcquireSlotForTest("up") {
		t.Fatal("second acquire accepted beyond limit 1")
	}
}
