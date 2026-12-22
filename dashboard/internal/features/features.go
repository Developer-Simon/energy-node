// Package features decides which dashboard features a node offers, per
// install form (Pi image, add-on, compose).
package features

import (
	"fmt"
	"strings"
)

// Form is the install form of the node.
type Form string

const (
	FormPi      Form = "pi"
	FormAddon   Form = "addon"
	FormCompose Form = "compose"
)

// EnvVar is the environment variable that selects the form.
const EnvVar = "ENERGY_NODE_FORM"

// ParseForm reads a form value. Surrounding spaces and case are ignored, an
// empty value means FormPi.
func ParseForm(value string) (Form, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "pi":
		return FormPi, nil
	case "addon":
		return FormAddon, nil
	case "compose":
		return FormCompose, nil
	}
	return "", fmt.Errorf("unbekannte Form %q in %s, erlaubt: pi, addon, compose", value, EnvVar)
}

// Feature names one dashboard feature.
type Feature string

const (
	Network         Feature = "network"
	Storage         Feature = "storage"
	HostPower       Feature = "host_power"
	StorageHealth   Feature = "storage_health"
	HAPortsExpert   Feature = "ha_ports_expert"
	UpdateInstall   Feature = "update_install"
	TimezoneEdit    Feature = "timezone_edit"
	SystemPackages  Feature = "system_packages"
	Example         Feature = "example"
	HAPorts         Feature = "ha_ports"
	DeviceServices  Feature = "device_services"
	LocalUsers      Feature = "local_users"
	Companion       Feature = "companion"
	ListenSettings  Feature = "listen_settings"
	UpdateCheck     Feature = "update_check"
	NodeMetrics     Feature = "node_metrics"
	DiscoveryDelete Feature = "discovery_delete"
	BrokerEdit      Feature = "broker_edit"
	Bridge          Feature = "bridge"
	BridgeApply     Feature = "bridge_apply"
	Tailscale       Feature = "tailscale"
	TinyTuya        Feature = "tinytuya"
	Automation      Feature = "automation"
	MQTTPage        Feature = "mqtt_page"
	HALogin         Feature = "ha_login"
	HAReturn        Feature = "ha_return"
	HASource        Feature = "ha_source"
	HASwitch        Feature = "ha_switch"
)

// Inputs describes the node for Build.
//
// Installed == nil means every service counts as installed.
// DeviceSource == "" means "mqtt".
type Inputs struct {
	Form         Form
	Installed    func(key string) bool
	DeviceSource string
	OwnBroker    bool
}

// allow says how a form treats a feature.
type allow int

const (
	no         allow = iota // never offered in this form
	yes                     // always offered in this form
	installed               // offered if the service rule.key is installed
	ownBroker               // offered only with an own MQTT broker
	mqttSource              // offered only when the device source is "mqtt"
	haSource                // offered only when the device source is "ha"
)

// rule holds the allow mode for each form. key is the installed_services key
// used by the installed mode.
type rule struct {
	pi, addon, compose allow
	key                string
}

var rules = map[Feature]rule{
	Network:         {pi: yes, addon: no, compose: no},
	Storage:         {pi: yes, addon: no, compose: no},
	HostPower:       {pi: yes, addon: no, compose: no},
	StorageHealth:   {pi: yes, addon: no, compose: no},
	HAPortsExpert:   {pi: yes, addon: no, compose: no},
	UpdateInstall:   {pi: yes, addon: no, compose: no},
	TimezoneEdit:    {pi: yes, addon: no, compose: no},
	SystemPackages:  {pi: yes, addon: no, compose: no},
	Example:         {pi: yes, addon: no, compose: no},
	HAPorts:         {pi: yes, addon: no, compose: yes},
	DeviceServices:  {pi: yes, addon: no, compose: yes},
	LocalUsers:      {pi: yes, addon: no, compose: yes},
	Companion:       {pi: yes, addon: no, compose: yes},
	ListenSettings:  {pi: yes, addon: no, compose: yes},
	UpdateCheck:     {pi: yes, addon: no, compose: yes},
	NodeMetrics:     {pi: yes, addon: no, compose: yes},
	DiscoveryDelete: {pi: yes, addon: no, compose: yes},
	BrokerEdit:      {pi: yes, addon: no, compose: yes},
	Bridge:          {pi: yes, addon: no, compose: yes},
	BridgeApply:     {pi: yes, addon: no, compose: ownBroker},
	Tailscale:       {pi: installed, addon: no, compose: installed, key: "tailscale"},
	TinyTuya:        {pi: installed, addon: no, compose: installed, key: "tuya"},
	Automation:      {pi: installed, addon: yes, compose: installed, key: "automation"},
	MQTTPage:        {pi: yes, addon: mqttSource, compose: yes},
	HALogin:         {pi: no, addon: yes, compose: no},
	HAReturn:        {pi: yes, addon: no, compose: yes},
	HASource:        {pi: no, addon: haSource, compose: no},
	HASwitch:        {pi: no, addon: yes, compose: no},
}

// Set is the resolved feature list of one node. The zero value behaves like
// Default.
type Set struct {
	form       Form
	has        map[Feature]bool
	formAllows map[Feature]bool
}

// Build evaluates the rule table for the given node.
func Build(in Inputs) Set {
	form := in.Form
	if form == "" {
		form = FormPi
	}
	source := in.DeviceSource
	if source == "" {
		source = "mqtt"
	}
	s := Set{
		form:       form,
		has:        make(map[Feature]bool, len(rules)),
		formAllows: make(map[Feature]bool, len(rules)),
	}
	for f, r := range rules {
		var a allow
		switch form {
		case FormPi:
			a = r.pi
		case FormAddon:
			a = r.addon
		case FormCompose:
			a = r.compose
		}
		ok := false
		switch a {
		case yes, installed:
			ok = true
		case ownBroker:
			ok = in.OwnBroker
		case mqttSource:
			ok = source == "mqtt"
		case haSource:
			ok = source == "ha"
		}
		s.formAllows[f] = ok
		s.has[f] = ok && (a != installed || in.Installed == nil || in.Installed(r.key))
	}
	return s
}

// Default is the feature list of the Pi form with everything installed.
func Default() Set {
	return Build(Inputs{Form: FormPi})
}

func (s Set) resolved() Set {
	if s.has == nil {
		return Default()
	}
	return s
}

// Has reports whether the feature is offered on this node.
func (s Set) Has(f Feature) bool {
	return s.resolved().has[f]
}

// FormAllows reports whether the form offers the feature, ignoring
// installed_services.
func (s Set) FormAllows(f Feature) bool {
	return s.resolved().formAllows[f]
}

// Form returns the install form.
func (s Set) Form() Form {
	return s.resolved().form
}

// Map returns every feature keyed by its string value.
func (s Set) Map() map[string]bool {
	r := s.resolved()
	out := make(map[string]bool, len(r.has))
	for f, v := range r.has {
		out[string(f)] = v
	}
	return out
}
