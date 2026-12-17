package socket

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	syncpkg "github.com/taigrr/blastd/internal/sync"
)

func TestSyncBusyDoesNotConsumeRateLimit(t *testing.T) {
	server, _ := setupTestSocket(t)
	var calls atomic.Int64
	server.SetSyncFunc(func() error {
		if calls.Add(1) <= int64(syncRateLimit+1) {
			return fmt.Errorf("background drain: %w", syncpkg.ErrSyncInProgress)
		}
		return nil
	})
	conn := dial(t, server)
	for attempt := range syncRateLimit + 1 {
		response := sendAndRecv(t, conn, Request{Type: "sync"})
		if response.OK || !strings.Contains(response.Error, syncpkg.ErrSyncInProgress.Error()) {
			t.Fatalf("busy attempt %d: %+v", attempt, response)
		}
	}
	for attempt := range syncRateLimit {
		if response := sendAndRecv(t, conn, Request{Type: "sync"}); !response.OK {
			t.Fatalf("successful attempt %d after busy calls: %+v", attempt, response)
		}
	}
	response := sendAndRecv(t, conn, Request{Type: "sync"})
	if response.OK || !strings.HasPrefix(response.Error, "rate limited:") {
		t.Fatalf("request beyond allowance: %+v", response)
	}
	if got, want := calls.Load(), int64(2*syncRateLimit+1); got != want {
		t.Fatalf("sync callback calls = %d, want %d", got, want)
	}
}

func TestSyncFailuresConsumeRateLimit(t *testing.T) {
	server, _ := setupTestSocket(t)
	var calls atomic.Int64
	syncErr := errors.New("upstream unavailable")
	server.SetSyncFunc(func() error {
		calls.Add(1)
		return syncErr
	})
	conn := dial(t, server)
	for attempt := range syncRateLimit {
		response := sendAndRecv(t, conn, Request{Type: "sync"})
		if response.OK || response.Error != syncErr.Error() {
			t.Fatalf("failed attempt %d: %+v", attempt, response)
		}
	}
	response := sendAndRecv(t, conn, Request{Type: "sync"})
	if response.OK || !strings.HasPrefix(response.Error, "rate limited:") {
		t.Fatalf("request beyond allowance: %+v", response)
	}
	if got := calls.Load(); got != int64(syncRateLimit) {
		t.Fatalf("sync callback calls = %d, want %d", got, syncRateLimit)
	}
}
