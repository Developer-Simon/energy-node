package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

func TestNewSystemBackendsPerForm(t *testing.T) {
	env := func(key string) string {
		if key == systemactions.S6DirEnv {
			return "/tmp/s6"
		}
		return ""
	}

	t.Run("pi uses systemd status", func(t *testing.T) {
		_, status := newSystemBackends(features.FormPi, env, "/usr/local/bin/helper", "/etc/config.json", "/data", "tailscale")
		if _, ok := status.(systemactions.SystemdStatus); !ok {
			t.Fatalf("status = %T, want systemactions.SystemdStatus", status)
		}
	})

	t.Run("pi without helper reports the missing helper", func(t *testing.T) {
		exec, _ := newSystemBackends(features.FormPi, env, "", "/etc/config.json", "/data", "tailscale")
		err := exec.Execute(context.Background(), systemactions.Reboot)
		if err == nil || !strings.Contains(err.Error(), "system action helper is not configured") {
			t.Fatalf("Execute(reboot) error = %v, want helper not configured", err)
		}
	})

	for _, form := range []features.Form{features.FormAddon, features.FormCompose} {
		t.Run(string(form)+" uses s6 status from the env dir", func(t *testing.T) {
			exec, status := newSystemBackends(form, env, "", "/etc/config.json", "/data", "tailscale")
			s6, ok := status.(systemactions.S6Status)
			if !ok {
				t.Fatalf("status = %T, want systemactions.S6Status", status)
			}
			if s6.Dir != "/tmp/s6" {
				t.Fatalf("S6Status.Dir = %q, want /tmp/s6", s6.Dir)
			}
			err := exec.Execute(context.Background(), systemactions.Reboot)
			if !errors.Is(err, systemactions.ErrNotAvailable) {
				t.Fatalf("Execute(reboot) error = %v, want ErrNotAvailable", err)
			}
		})
	}

	t.Run("s6 status dir empty falls back to the default", func(t *testing.T) {
		noEnv := func(string) string { return "" }
		_, status := newSystemBackends(features.FormAddon, noEnv, "", "/etc/config.json", "/data", "tailscale")
		s6, ok := status.(systemactions.S6Status)
		if !ok {
			t.Fatalf("status = %T, want systemactions.S6Status", status)
		}
		if s6.Dir != "" {
			t.Fatalf("S6Status.Dir = %q, want empty", s6.Dir)
		}
	})
}
