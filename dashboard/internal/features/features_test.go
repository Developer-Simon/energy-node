package features

import (
	"reflect"
	"testing"
)

// allFeatures lists every Feature constant. The per-form tables below must
// cover each of them.
var allFeatures = []Feature{
	Network, Storage, HostPower, StorageHealth, HAPortsExpert, UpdateInstall,
	TimezoneEdit, SystemPackages, Example,
	HAPorts, DeviceServices, LocalUsers, Companion, ListenSettings, UpdateCheck,
	NodeMetrics, DiscoveryDelete, BrokerEdit, Bridge,
	BridgeApply, Tailscale, TinyTuya, Automation, MQTTPage, HALogin, HAReturn,
	HASource, HASwitch,
}

// piOnly: features that only exist on the Pi form (Spec 4.5).
var piOnly = []Feature{Network, Storage, HostPower, StorageHealth, HAPortsExpert, UpdateInstall, TimezoneEdit, SystemPackages, Example}

// piCompose: features shared by the Pi and compose forms.
var piCompose = []Feature{HAPorts, DeviceServices, LocalUsers, Companion, ListenSettings, UpdateCheck, NodeMetrics, DiscoveryDelete, BrokerEdit, Bridge, HAReturn}

// want returns a map with every feature set to false, then the given
// features set to true.
func want(trueList ...[]Feature) map[Feature]bool {
	m := map[Feature]bool{}
	for _, f := range allFeatures {
		m[f] = false
	}
	for _, list := range trueList {
		for _, f := range list {
			m[f] = true
		}
	}
	return m
}

func TestFeatureTablePerForm(t *testing.T) {
	// Spec 4.5, alles installiert, Quelle mqtt, kein eigener Broker.
	tests := []struct {
		name string
		form Form
		want map[Feature]bool
	}{
		{
			name: "pi",
			form: FormPi,
			want: want(piOnly, piCompose, []Feature{BridgeApply, Tailscale, TinyTuya, Automation, MQTTPage}),
		},
		{
			name: "addon",
			form: FormAddon,
			want: want([]Feature{Automation, MQTTPage, HALogin, HASwitch}),
		},
		{
			name: "compose",
			form: FormCompose,
			want: want(piCompose, []Feature{Tailscale, TinyTuya, Automation, MQTTPage}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(Inputs{Form: tt.form})
			for _, f := range allFeatures {
				if got := s.Has(f); got != tt.want[f] {
					t.Errorf("Has(%q) = %v, want %v", f, got, tt.want[f])
				}
			}
			if got := s.Map(); len(got) != len(allFeatures) {
				t.Errorf("Map() has %d keys, want %d", len(got), len(allFeatures))
			}
			for _, f := range allFeatures {
				if got, ok := s.Map()[string(f)]; !ok || got != tt.want[f] {
					t.Errorf("Map()[%q] = %v (present %v), want %v", f, got, ok, tt.want[f])
				}
			}
			if s.Form() != tt.form {
				t.Errorf("Form() = %q, want %q", s.Form(), tt.form)
			}
		})
	}
}

func TestInstalledServicesOnlyWhereTheFormFollowsThem(t *testing.T) {
	notInstalled := func(key string) bool {
		return key != "tailscale" && key != "tuya" && key != "automation"
	}
	tests := []struct {
		name                string
		form                Form
		wantTailscale       bool
		wantTinyTuya        bool
		wantAutomation      bool
		formAllowsTailscale bool
	}{
		{name: "pi loses installed services", form: FormPi, wantTailscale: false, wantTinyTuya: false, wantAutomation: false, formAllowsTailscale: true},
		{name: "compose loses installed services", form: FormCompose, wantTailscale: false, wantTinyTuya: false, wantAutomation: false, formAllowsTailscale: true},
		{name: "addon keeps automation", form: FormAddon, wantTailscale: false, wantTinyTuya: false, wantAutomation: true, formAllowsTailscale: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(Inputs{Form: tt.form, Installed: notInstalled})
			if got := s.Has(Tailscale); got != tt.wantTailscale {
				t.Errorf("Has(Tailscale) = %v, want %v", got, tt.wantTailscale)
			}
			if got := s.Has(TinyTuya); got != tt.wantTinyTuya {
				t.Errorf("Has(TinyTuya) = %v, want %v", got, tt.wantTinyTuya)
			}
			if got := s.Has(Automation); got != tt.wantAutomation {
				t.Errorf("Has(Automation) = %v, want %v", got, tt.wantAutomation)
			}
			if got := s.FormAllows(Tailscale); got != tt.formAllowsTailscale {
				t.Errorf("FormAllows(Tailscale) = %v, want %v", got, tt.formAllowsTailscale)
			}
		})
	}
}

func TestBridgeApplyInComposeNeedsOwnBroker(t *testing.T) {
	tests := []struct {
		name      string
		form      Form
		ownBroker bool
		want      bool
	}{
		{name: "compose without own broker", form: FormCompose, ownBroker: false, want: false},
		{name: "compose with own broker", form: FormCompose, ownBroker: true, want: true},
		{name: "pi always", form: FormPi, ownBroker: false, want: true},
		{name: "addon never", form: FormAddon, ownBroker: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(Inputs{Form: tt.form, OwnBroker: tt.ownBroker})
			if got := s.Has(BridgeApply); got != tt.want {
				t.Errorf("Has(BridgeApply) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMQTTPageInAddonFollowsTheSource(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   bool
	}{
		{name: "ha source hides the page", source: "ha", want: false},
		{name: "empty source means mqtt", source: "", want: true},
		{name: "mqtt source shows the page", source: "mqtt", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(Inputs{Form: FormAddon, DeviceSource: tt.source})
			if got := s.Has(MQTTPage); got != tt.want {
				t.Errorf("Has(MQTTPage) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestZeroSetIsDefault(t *testing.T) {
	var zero Set
	def := Default()
	if !reflect.DeepEqual(zero.Map(), def.Map()) {
		t.Errorf("Set{}.Map() = %v, want %v", zero.Map(), def.Map())
	}
	if zero.Form() != FormPi {
		t.Errorf("Set{}.Form() = %q, want %q", zero.Form(), FormPi)
	}
	if zero.Has(HALogin) {
		t.Errorf("Set{}.Has(HALogin) = true, want false")
	}
	for _, f := range allFeatures {
		if zero.Has(f) != def.Has(f) {
			t.Errorf("Set{}.Has(%q) = %v, Default() = %v", f, zero.Has(f), def.Has(f))
		}
		if zero.FormAllows(f) != def.FormAllows(f) {
			t.Errorf("Set{}.FormAllows(%q) = %v, Default() = %v", f, zero.FormAllows(f), def.FormAllows(f))
		}
	}
}

func TestParseForm(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Form
		wantErr string
	}{
		{name: "empty is pi", input: "", want: FormPi},
		{name: "trimmed and lowered addon", input: " Addon ", want: FormAddon},
		{name: "uppercase compose", input: "COMPOSE", want: FormCompose},
		{name: "unknown value", input: "addOn2", wantErr: `unbekannte Form "addOn2" in ENERGY_NODE_FORM, erlaubt: pi, addon, compose`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseForm(tt.input)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("ParseForm(%q) error = nil, want %q", tt.input, tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Errorf("ParseForm(%q) error = %q, want %q", tt.input, err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseForm(%q) error = %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("ParseForm(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestEnvVarName(t *testing.T) {
	if EnvVar != "ENERGY_NODE_FORM" {
		t.Errorf("EnvVar = %q, want ENERGY_NODE_FORM", EnvVar)
	}
}

func TestHASourceOnlyInAddonWithHASource(t *testing.T) {
	tests := []struct {
		name   string
		form   Form
		source string
		want   bool
	}{
		{name: "pi with ha source", form: FormPi, source: "ha", want: false},
		{name: "addon with mqtt source", form: FormAddon, source: "mqtt", want: false},
		{name: "addon with ha source", form: FormAddon, source: "ha", want: true},
		{name: "compose with ha source", form: FormCompose, source: "ha", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(Inputs{Form: tt.form, DeviceSource: tt.source})
			if got := s.Has(HASource); got != tt.want {
				t.Errorf("Has(HASource) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHASwitchOnlyInAddon(t *testing.T) {
	tests := []struct {
		name   string
		form   Form
		source string
		want   bool
	}{
		{name: "addon with mqtt source", form: FormAddon, source: "mqtt", want: true},
		{name: "addon with ha source", form: FormAddon, source: "ha", want: true},
		{name: "pi", form: FormPi, source: "mqtt", want: false},
		{name: "compose", form: FormCompose, source: "mqtt", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Build(Inputs{Form: tt.form, DeviceSource: tt.source})
			if got := s.Has(HASwitch); got != tt.want {
				t.Errorf("Has(HASwitch) = %v, want %v", got, tt.want)
			}
		})
	}
}
