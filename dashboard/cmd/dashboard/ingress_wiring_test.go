package main

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

func envFrom(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestIngressOptionsOnlyInTheAddon(t *testing.T) {
	for _, form := range []features.Form{features.FormPi, features.FormCompose} {
		opts, err := ingressOptions(form, envFrom(map[string]string{"SUPERVISOR_TOKEN": "tok"}))
		if err != nil {
			t.Fatalf("form %s: %v", form, err)
		}
		if opts != nil {
			t.Fatalf("form %s: ingress options = %+v, want nil", form, opts)
		}
	}

	opts, err := ingressOptions(features.FormAddon, envFrom(map[string]string{"SUPERVISOR_TOKEN": "tok"}))
	if err != nil {
		t.Fatalf("addon: %v", err)
	}
	if opts == nil {
		t.Fatal("addon: ingress options are nil")
	}
	if opts.Peer != "172.30.32.2" {
		t.Fatalf("default peer = %q, want 172.30.32.2", opts.Peer)
	}
	admins, ok := opts.Admins.(*auth.SupervisorAdmins)
	if !ok {
		t.Fatalf("admins = %T, want *auth.SupervisorAdmins", opts.Admins)
	}
	if admins.Token != "tok" {
		t.Fatalf("admins token = %q, want tok from SUPERVISOR_TOKEN", admins.Token)
	}
	if admins.URL != "ws://supervisor/core/websocket" {
		t.Fatalf("admins URL = %q", admins.URL)
	}
}

func TestIngressOptionsPeerOverride(t *testing.T) {
	opts, err := ingressOptions(features.FormAddon, envFrom(map[string]string{"ENERGY_NODE_INGRESS_PEER": "127.0.0.1"}))
	if err != nil {
		t.Fatalf("addon: %v", err)
	}
	if opts == nil || opts.Peer != "127.0.0.1" {
		t.Fatalf("peer = %+v, want 127.0.0.1", opts)
	}
}
