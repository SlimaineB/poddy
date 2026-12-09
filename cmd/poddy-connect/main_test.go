package main

import (
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestNextConnectBackoff(t *testing.T) {
	cases := []struct {
		in, want time.Duration
	}{
		{0, connectInitialBackoff},
		{connectInitialBackoff, connectInitialBackoff * 2},
		{connectMaxBackoff, connectMaxBackoff},
		{connectMaxBackoff * 2, connectMaxBackoff},
	}
	for _, c := range cases {
		if got := nextConnectBackoff(c.in); got != c.want {
			t.Errorf("nextConnectBackoff(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestConnectJitterWithinRange(t *testing.T) {
	for i := 0; i < 100; i++ {
		j := connectJitter(time.Second)
		if j < 0 || j > time.Second/2 {
			t.Fatalf("jitter out of range: %v", j)
		}
	}
	if connectJitter(0) != 0 {
		t.Fatal("zero duration should yield zero jitter")
	}
}

func TestWaitBackoffTimerFires(t *testing.T) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	if err := waitBackoff(stop, 10*time.Millisecond); err != nil {
		t.Fatalf("waitBackoff returned error on timer: %v", err)
	}
	signal.Stop(stop)
}

func TestWaitBackoffStopped(t *testing.T) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	signal.Stop(stop)
	close(stop)
	if err := waitBackoff(stop, time.Hour); err == nil {
		t.Fatal("waitBackoff should return errStopped when the stop channel is closed")
	}
}
