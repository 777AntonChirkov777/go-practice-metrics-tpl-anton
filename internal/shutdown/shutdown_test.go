package shutdown

import (
	"context"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignals(t *testing.T) {
	assert.ElementsMatch(t,
		[]os.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT},
		Signals())
}

func TestNotifyContextCancelsOnEachSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows процесс не может послать себе SIGTERM, SIGINT и SIGQUIT")
	}

	self, err := os.FindProcess(os.Getpid())
	require.NoError(t, err)

	for _, sig := range Signals() {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, stop := NotifyContext(context.Background())
			defer stop()

			require.NoError(t, self.Signal(sig))

			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Fatalf("контекст не отменён по сигналу %v", sig)
			}
		})
	}
}
