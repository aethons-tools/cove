package signal

import (
	"testing"
	"time"
)

func TestCoalesceBurstIsOneBatch(t *testing.T) {
	in := make(chan Signal)
	out := Coalesce(in, 20*time.Millisecond)
	for _, id := range []string{"b:1", "b:2", "b:3"} {
		in <- boardSignal(id)
	}
	select {
	case batch := <-out:
		if len(batch) != 3 || batch[0].ID != "b:1" || batch[2].ID != "b:3" {
			t.Errorf("batch = %v, want b:1..b:3", batch)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no batch")
	}
	close(in)
	if _, ok := <-out; ok {
		t.Error("out still open after in closed")
	}
}

func TestCoalesceGrowsWhileConsumerBusy(t *testing.T) {
	in := make(chan Signal, 8)
	out := Coalesce(in, time.Millisecond)
	in <- boardSignal("b:1")
	time.Sleep(30 * time.Millisecond) // the batch is ready; nobody reads
	in <- boardSignal("b:2")
	in <- boardSignal("b:3")
	time.Sleep(30 * time.Millisecond)
	if batch := <-out; len(batch) != 3 {
		t.Errorf("batch = %d signals, want 3", len(batch))
	}
}

func TestCoalesceFlushesOnClose(t *testing.T) {
	in := make(chan Signal, 1)
	out := Coalesce(in, time.Hour)
	in <- boardSignal("b:1")
	close(in)
	if batch := <-out; len(batch) != 1 {
		t.Errorf("last batch = %v", batch)
	}
	if _, ok := <-out; ok {
		t.Error("out still open")
	}
}
