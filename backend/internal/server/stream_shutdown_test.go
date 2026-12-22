package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestClaudeDrainDuringReload(t *testing.T) {
	for _, phase := range []string{"service_stop", "direct_shutdown", "reload_complete", "preempt", "force"} {
		t.Run(phase, func(t *testing.T) {
			var streams streamShutdown
			var callbacks []func()
			server := &http.Server{}
			signal := streams.bind(server, &callbacks)
			preempt, force := make(chan struct{}), make(chan struct{})
			if phase == "service_stop" {
				callbacks[0]()
			} else if phase == "direct_shutdown" {
				require.NoError(t, server.Shutdown(context.Background()))
			} else {
				finish := streams.holdForReload(preempt, force)
				defer finish()
				callbacks[0]()
				require.NoError(t, server.Shutdown(context.Background()))
				require.NoError(t, signal.Err(), "retiring the HTTP listener must not interrupt Claude metering")
				switch phase {
				case "preempt":
					close(preempt)
				case "force":
					close(force)
				default:
					finish()
				}
			}
			select {
			case <-signal.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("stop signal not delivered")
			}
		})
	}
}
