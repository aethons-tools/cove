package signal

import "time"

// Coalesce turns bursts on in into batches, so a consumer does one read per
// burst: a batch is ready wait after its first signal, and while the
// consumer is still busy with the last batch, the next one keeps growing.
// The returned channel closes, after a last batch, once in closes; the
// consumer must read it until then.
func Coalesce(in <-chan Signal, wait time.Duration) <-chan []Signal {
	out := make(chan []Signal)
	go func() {
		defer close(out)
		var (
			batch []Signal
			timer *time.Timer
			due   <-chan time.Time
			ready bool
		)
		for {
			var send chan<- []Signal
			if ready {
				send = out
			}
			select {
			case s, ok := <-in:
				if !ok {
					if timer != nil {
						timer.Stop()
					}
					if len(batch) > 0 {
						out <- batch
					}
					return
				}
				batch = append(batch, s)
				if !ready && due == nil {
					timer = time.NewTimer(wait)
					due = timer.C
				}
			case <-due:
				timer, due, ready = nil, nil, true
			case send <- batch:
				batch, ready = nil, false
			}
		}
	}()
	return out
}
