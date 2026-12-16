package jam

import (
	"strings"
	"testing"
)

func TestMemUnitStore(t *testing.T) {
	testUnitStore(t, func(pub UnitPublisher) unitStoreUnderTest { return memUnitsUnderTest{NewMemUnitStore(pub, nil)} })
}

// The raise-failure comment names the error, the project and the role.
func TestOutboxOpsRaiseFailedComment(t *testing.T) {
	s := UnitState{Project: "prj_a", Ref: &UnitRef{Connection: "linear", Key: "AET-1"}}
	ops := outboxOps(s, jamEv(RaiseFailedData{Role: "coder", Error: "kit not ready"}))
	if len(ops) != 2 || ops[0].IsMove() || !ops[1].IsMove() {
		t.Fatalf("ops = %+v", ops)
	}
	for _, want := range []string{"prj_a", "coder", "kit not ready"} {
		if !strings.Contains(ops[0].Comment, want) {
			t.Errorf("comment %q doesn't name %q", ops[0].Comment, want)
		}
	}
}
