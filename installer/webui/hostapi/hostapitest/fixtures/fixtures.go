// Package fixtures liefert die Vorlagen der Attrappe: Vorprüfung, Schritte des
// Manifests, Vorgabe-Auswahl und die Home-Assistant-Ports. Der Testwirt
// cmd/fakehost und der Expertenmodus-Wirt cmd/fakehost-expert nutzen sie
// gemeinsam, damit beide dieselben Bildschirme zeigen.
package fixtures

import "github.com/Developer-Simon/energy-node-webui/hostapi"

// Precheck ist die Vorprüfung der Vorlage (Debian 12 mit Python 3.11).
func Precheck() *hostapi.Precheck {
	return &hostapi.Precheck{
		OSID: "debian", OSVersionID: "12", OSPrettyName: "Raspberry Pi OS Lite 12 (bookworm)",
		Arch: "armv6l", PythonABI: "cp311", PythonVersion: "3.11.2",
		DiskFreeMB: 12698, DiskTotalMB: 30413, SudoNopasswd: true, Internet: true,
		Timezone: "Etc/UTC", ArchOK: true, PythonABIOK: true, DiskOK: true,
		Blocking: []string{}, Warnings: []string{"TIMEZONE_UTC"},
	}
}

// Manifest ist das Manifest der Vorlage. update liefert den Stand eines
// Updates: dort fehlt das Beispiel (Schritt 89) als Erstinstallation.
func Manifest(update bool) *hostapi.ManifestView {
	steps := []hostapi.StepView{
		{ID: "10"},
		{ID: "15", Optional: true, Default: true},
		{ID: "17", Optional: true, Default: false},
		{ID: "20"}, {ID: "30"},
		{ID: "35", Optional: true, Default: false, Requires: "83"},
		{ID: "40", Optional: true, Default: true},
		{ID: "41", Optional: true, Default: true, Requires: "40"},
		{ID: "50"}, {ID: "60"},
		{ID: "70", Optional: true, Default: true},
		{ID: "81", ServiceID: "apsystems", Unit: "apsystems-ez1.service", Optional: true, Default: true, Kind: "device"},
		{ID: "82", ServiceID: "battery_soc", Unit: "battery-soc.service", Optional: true, Default: false, Kind: "device"},
		{ID: "83", ServiceID: "shelly", Unit: "shelly-rpc.service", Optional: true, Default: true, Kind: "device"},
		{ID: "84", ServiceID: "trucki", Unit: "trucki-http.service", Optional: true, Default: true, Kind: "device"},
		{ID: "85", ServiceID: "tuya", Unit: "tuya.service", Optional: true, Default: true, Kind: "device"},
		{ID: "87", Optional: true, Default: true, HAPorts: true},
		{ID: "88", ServiceID: "automation", Unit: "automation.service", Optional: true, Default: true, Kind: "service"},
	}
	if !update {
		// Das Beispiel (Schritt 89): nur bei der Erstinstallation, braucht
		// APsystems, Shelly und die Automation. Seine Vorgabe "an" gilt nur
		// dort, ein Update laesst es aus.
		steps = append(steps, hostapi.StepView{ID: "89", Optional: true, Default: true, FirstInstallOnly: true, Requires: "81,83,88"})
	}
	if update {
		steps = append(steps, hostapi.StepView{ID: "89", ServiceID: "modbus", Unit: "modbus.service", Optional: true, Default: false, Kind: "service"})
	}
	return &hostapi.ManifestView{
		BundleVersion: "v1.4.2", Arch: "armv6", PythonABI: "cp311",
		TargetUser: "energynode", TargetBase: "/home/energynode",
		Components: map[string]string{
			"bootstrap": "v1.4.2", "dashboard": "1.4.2", "services": "3.7.1",
			"energy_node_common": "1.4.2", "battery_soc_core": "0.9.3",
			"tinytuya": "1.16.0", "paho-mqtt": "2.1.0",
		},
		Steps: steps, HasCaddy: true,
		BundleBytes: 41 * 1024 * 1024, WheelCount: 12, UnitCount: 8, TemplateCount: 7,
	}
}

// DefaultSelection ist die Vorgabe-Auswahl der Schritte, eine frische Kopie je Aufruf.
func DefaultSelection() map[string]bool {
	return map[string]bool{"15": true, "17": false, "35": false, "40": true, "41": true, "70": true, "81": true, "82": false, "83": true, "84": true, "85": true, "88": true, "89": true}
}

// HAPorts is the offer of the Home Assistant ports. The standard
// scenarios show two ports, one installable and one that needs a newer
// Python. ha-ports-offline has no catalog to read, ha-ports-armv6 is a node
// without a port build.
func HAPorts(name string) *hostapi.HAPortsView {
	switch name {
	case "ha-ports-offline":
		return &hostapi.HAPortsView{Status: "offline", Ports: []hostapi.HAPortView{}}
	case "ha-ports-armv6":
		return &hostapi.HAPortsView{Status: "arch_unsupported", Ports: []hostapi.HAPortView{}}
	}
	if name == "ha-ports-many" {
		return &hostapi.HAPortsView{Status: "ok", Ports: SimulatedPorts()}
	}
	return &hostapi.HAPortsView{Status: "ok", Ports: SimulatedPorts()[:2]}
}

// Stroke icons on a 24x24 grid, the style of the module icons.
const (
	iconSun    = "M12 7a5 5 0 1 0 0 10a5 5 0 0 0 0-10zM12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5L19 19M19 5l-1.5 1.5M6.5 17.5L5 19"
	iconBolt   = "M13 2L5 14h6l-1 8l8-12h-6z"
	iconCloud  = "M7 18a4 4 0 0 1-.5-8a5.5 5.5 0 0 1 10.6 1.2A3.5 3.5 0 0 1 17 18z"
	iconTemp   = "M10 14V5a2 2 0 0 1 4 0v9a4 4 0 1 1-4 0z"
	iconDrop   = "M12 3s6 6.5 6 11a6 6 0 0 1-12 0c0-4.5 6-11 6-11z"
	iconWind   = "M3 8h10a3 3 0 1 0-3-3M3 12h15a3 3 0 1 1-3 3M3 16h7"
	iconHome   = "M3 11l9-8l9 8M5 10v10h14V10M10 20v-6h4v6"
	iconCar    = "M5 16v-4l2-5h10l2 5v4M3 16h18M7 19v-3M17 19v-3M7 12h10"
	iconPlug   = "M9 3v5M15 3v5M6 8h12v3a6 6 0 0 1-12 0zM12 17v4"
	iconGauge  = "M4 18a9 9 0 1 1 16 0M12 13l4-4"
	iconLeaf   = "M5 19c0-9 5-14 15-14c0 10-5 15-14 15M5 19l8-8"
	iconSignal = "M4 18v-3M9 18v-7M14 18v-11M19 18v-15"
)

// SimulatedPorts is a catalog long enough to show the "show all" dialog.
func SimulatedPorts() []hostapi.HAPortView {
	type row struct{ domain, de, en, dde, den, icon, reason string }
	rows := []row{
		{"nordpool", "Nord Pool", "Nord Pool", "Strompreise für Deutschland und weitere Zonen", "Power prices for Germany and other zones", iconBolt, ""},
		{"forecast_solar", "Forecast.Solar", "Forecast.Solar", "Solarprognose für Ihre Anlage", "Solar forecast for your system", iconSun, "PYTHON_TOO_OLD"},
		{"open_meteo", "Open-Meteo", "Open-Meteo", "Wetterdaten ohne Anmeldung", "Weather data without an account", iconCloud, ""},
		{"met", "Met.no", "Met.no", "Wetter vom norwegischen Wetterdienst", "Weather from the Norwegian service", iconCloud, ""},
		{"pvpc", "PVPC", "PVPC", "Strompreise Spanien", "Power prices Spain", iconBolt, ""},
		{"tibber", "Tibber", "Tibber", "Preise und Verbrauch bei Tibber", "Tibber prices and usage", iconPlug, ""},
		{"awattar", "aWATTar", "aWATTar", "Börsenpreise Deutschland und Österreich", "Spot prices Germany and Austria", iconBolt, ""},
		{"solcast", "Solcast", "Solcast", "Solarprognose mit Satellitendaten", "Solar forecast from satellite data", iconSun, ""},
		{"uv", "UV-Index", "UV index", "Aktueller UV-Index", "Current UV index", iconSun, ""},
		{"pollen", "Pollenflug", "Pollen", "Pollenbelastung der Region", "Regional pollen load", iconLeaf, ""},
		{"waqi", "Luftqualität", "Air quality", "Luftgüte von WAQI", "Air quality from WAQI", iconWind, ""},
		{"dwd", "DWD Warnungen", "DWD warnings", "Wetterwarnungen des Deutschen Wetterdienstes", "Warnings from the German weather service", iconCloud, ""},
		{"tankerkoenig", "Tankerkönig", "Tankerkoenig", "Spritpreise in der Nähe", "Fuel prices nearby", iconCar, ""},
		{"co2signal", "CO₂-Signal", "CO2 signal", "CO₂-Intensität des Stromnetzes", "Grid carbon intensity", iconLeaf, ""},
		{"energyzero", "EnergyZero", "EnergyZero", "Preise EnergyZero", "EnergyZero prices", iconBolt, ""},
		{"easyenergy", "easyEnergy", "easyEnergy", "Preise easyEnergy", "easyEnergy prices", iconBolt, ""},
		{"irm_kmi", "IRM KMI", "IRM KMI", "Wetter Belgien", "Weather Belgium", iconCloud, ""},
		{"sun", "Sonne", "Sun", "Sonnenstand und Auf- und Untergang", "Sun position, sunrise and sunset", iconSun, ""},
		{"moon", "Mond", "Moon", "Mondphase", "Moon phase", iconSun, ""},
		{"worldtides", "Gezeiten", "Tides", "Gezeitenvorhersage", "Tide forecast", iconDrop, ""},
		{"rainforecast", "Regenradar", "Rain radar", "Regen in den nächsten Stunden", "Rain in the next hours", iconDrop, ""},
		{"windy", "Wind", "Wind", "Windvorhersage", "Wind forecast", iconWind, ""},
		{"heatpump_cop", "Wärmepumpe", "Heat pump", "COP aus Außentemperatur", "COP from outdoor temperature", iconTemp, "LAYER_TOO_OLD"},
		{"gasprice", "Gaspreis", "Gas price", "Gaspreis Börse", "Gas spot price", iconGauge, ""},
		{"bluetooth_scale", "Netzfrequenz", "Grid frequency", "Frequenz des Stromnetzes", "Grid frequency", iconSignal, ""},
		{"home_zone", "Zuhause", "Home", "Anwesenheit nach Zone", "Presence by zone", iconHome, ""},
	}
	out := make([]hostapi.HAPortView, 0, len(rows))
	for _, r := range rows {
		out = append(out, hostapi.HAPortView{
			Domain: r.domain, Version: "2026.12.0.post1", Icon: r.icon,
			Available: r.reason == "", Reason: r.reason,
			Title:       map[string]string{"de": r.de, "en": r.en},
			Description: map[string]string{"de": r.dde, "en": r.den},
		})
	}
	return out
}
