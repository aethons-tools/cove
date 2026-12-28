package jam

import (
	"testing"
)

func TestMemUnitStore(t *testing.T) {
	testUnitStore(t, func(pub UnitPublisher) unitStoreUnderTest { return memUnitsUnderTest{NewMemUnitStore(pub, nil)} })
}
