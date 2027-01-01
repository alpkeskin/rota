package proxy

import (
	"os"
	"testing"
	"time"
)

// Idle tunnels must wait in the runtime's poller. Blocking in poll(2) held an
// OS thread per direction, and Go aborts the process at 10000 threads.
func TestIdleTunnelsHoldNoThreads(t *testing.T) {
	threads := func() int {
		d, err := os.ReadDir("/proc/self/task")
		if err != nil {
			t.Fatal(err)
		}
		return len(d)
	}
	before := threads()
	for range 200 {
		_, a := tcpPipe(t)
		_, b := tcpPipe(t)
		go BidirectionalCopyCount(a, b) //nolint:errcheck
	}
	time.Sleep(time.Second)
	if n := threads() - before; n > 50 {
		t.Fatalf("200 idle tunnels hold %d threads", n)
	}
}
