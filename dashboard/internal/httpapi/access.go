package httpapi

import (
	"net/http"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

// routeGroup says which view permission a route needs before it is served.
type routeGroup int

const (
	// groupOpen routes have no view gate; their handlers keep their own checks.
	groupOpen routeGroup = iota
	// groupAnyView routes need at least one view_* permission.
	groupAnyView
	// groupPage routes need one specific view_* permission, which may depend on the request.
	groupPage
)

// routeAccess is the access rule of one route pattern. resolve is set only for
// groupPage routes whose permission depends on the path; otherwise view applies.
// feature names the dashboard feature the route belongs to; empty means the
// route is offered on every form.
type routeAccess struct {
	group   routeGroup
	feature features.Feature
	view    string
	resolve func(r *http.Request) string
}

// routeTable maps every registered pattern to its access rule. Keys are the
// exact patterns passed to HandleFunc or Handle. Open routes keep their own
// checks in the handler; anyView routes need one view_* permission; page routes
// need the view permission of their page.
var routeTable = map[string]routeAccess{
	// open
	"/":                                     {group: groupOpen},
	"/api/v1/health":                        {group: groupOpen},
	"/api/v1/runtime-cache":                 {group: groupOpen},
	"/static/":                              {group: groupOpen},
	"/i18n/":                                {group: groupOpen},
	"/redeploy/":                            {group: groupOpen},
	"/api/v1/versions":                      {group: groupOpen},
	"/api/v1/changelog":                     {group: groupOpen},
	"/api/v1/changelog/highlights":          {group: groupOpen},
	"/api/v1/updates/status":                {group: groupOpen, feature: features.UpdateCheck},
	"/api/v1/updates/check":                 {group: groupOpen, feature: features.UpdateCheck},
	"/api/v1/updates/progress":              {group: groupOpen, feature: features.UpdateInstall},
	"/api/v1/updates/install":               {group: groupOpen, feature: features.UpdateInstall},
	"/api/v1/auth/login":                    {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/auth/guest":                    {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/auth/session":                  {group: groupOpen},
	"/api/v1/auth/logout":                   {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/companion/":                    {group: groupOpen, feature: features.Companion},
	"/api/v1/system/restart-dashboard":      {group: groupOpen},
	"/api/v1/system/reboot":                 {group: groupOpen, feature: features.HostPower},
	"/api/v1/system/poweroff":               {group: groupOpen, feature: features.HostPower},
	"/api/v1/system/services/restart":       {group: groupOpen},
	"/api/v1/system/logs":                   {group: groupOpen},
	"/api/v1/system/logs/units":             {group: groupOpen},
	"/api/v1/system/config":                 {group: groupOpen},
	"/api/v1/system/config/schema":          {group: groupOpen},
	"/api/v1/system/config/revisions/":      {group: groupOpen},
	"/api/v1/system/services/status":        {group: groupOpen},
	"/api/v1/system/timezone":               {group: groupOpen, feature: features.TimezoneEdit},
	"/api/v1/health/storage":                {group: groupOpen, feature: features.StorageHealth},
	"/api/v1/settings":                      {group: groupOpen},
	"/api/v1/settings/":                     {group: groupOpen},
	"/api/v1/mqtt":                          {group: groupOpen},
	"/api/v1/mqtt/energy-device":            {group: groupOpen},
	"/api/v1/mqtt/node-settings":            {group: groupOpen},
	"/api/v1/example/stop":                  {group: groupOpen, feature: features.Example},
	"/api/v1/mqtt/test":                     {group: groupOpen, feature: features.BrokerEdit},
	"/api/v1/mqtt/broker":                   {group: groupOpen},
	"/api/v1/mqtt/legacy":                   {group: groupOpen},
	"/api/v1/mqtt/status":                   {group: groupOpen},
	"/api/v1/mqtt/bridge":                   {group: groupOpen, feature: features.Bridge},
	"/api/v1/mqtt/bridge/":                  {group: groupOpen, feature: features.Bridge},
	"/api/v1/mqtt/bridge/apply":             {group: groupOpen, feature: features.BridgeApply},
	"/api/v1/mqtt/bridge/credentials":       {group: groupOpen, feature: features.BridgeApply},
	"/api/v1/mqtt/bridge/restart":           {group: groupOpen, feature: features.BridgeApply},
	"/api/v1/mqtt/bridge/status":            {group: groupOpen, feature: features.Bridge},
	"/api/v1/tailscale/status":              {group: groupOpen, feature: features.Tailscale},
	"/api/v1/tailscale/prereqs":             {group: groupOpen, feature: features.Tailscale},
	"/api/v1/tailscale/login":               {group: groupOpen, feature: features.Tailscale},
	"/api/v1/tailscale/logout":              {group: groupOpen, feature: features.Tailscale},
	"/api/v1/tailscale/restart":             {group: groupOpen, feature: features.Tailscale},
	"/api/v1/network/status":                {group: groupOpen, feature: features.Network},
	"/api/v1/network/wifi/scan":             {group: groupOpen, feature: features.Network},
	"/api/v1/network/wifi/connect":          {group: groupOpen, feature: features.Network},
	"/api/v1/network/wifi/forget":           {group: groupOpen, feature: features.Network},
	"/api/v1/network/settings":              {group: groupOpen, feature: features.Network},
	"/api/v1/network/hotspot-secret":        {group: groupOpen, feature: features.Network},
	"/api/v1/tiny-tuya/devices":             {group: groupOpen, feature: features.TinyTuya},
	"/api/v1/tiny-tuya/status":              {group: groupOpen, feature: features.TinyTuya},
	"/api/v1/tiny-tuya/configure":           {group: groupOpen, feature: features.TinyTuya},
	"/api/v1/tiny-tuya/credentials":         {group: groupOpen, feature: features.TinyTuya},
	"/api/v1/users":                         {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/users/":                        {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/homeassistant":                 {group: groupOpen},
	"/api/v1/homeassistant/devices":         {group: groupOpen, feature: features.HASource},
	"/api/v1/homeassistant/devices/summary": {group: groupOpen, feature: features.HASource},
	"/api/v1/homeassistant/switch":          {group: groupOpen, feature: features.HASwitch},
	"/api/v1/homeassistant/switch/stay":     {group: groupOpen, feature: features.HASwitch},
	"/api/v1/homeassistant/switch/check":    {group: groupOpen, feature: features.HASwitch},
	"/api/v1/homeassistant/switch/preview":  {group: groupOpen, feature: features.HASwitch},
	"/api/v1/homeassistant/switch/back":     {group: groupOpen, feature: features.HASwitch},
	"/api/v1/homeassistant/roles":           {group: groupOpen, feature: features.HALogin},
	"/api/v1/homeassistant/accounts/":       {group: groupOpen, feature: features.HALogin},
	"/api/v1/onboarding":                    {group: groupOpen},
	"/api/v1/onboarding/":                   {group: groupOpen},
	"/api/v1/user-sessions":                 {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/user-sessions/":                {group: groupOpen, feature: features.LocalUsers},
	"/api/v1/history/exchange":              {group: groupOpen},
	"/api/v1/history/exchange/stream":       {group: groupOpen},
	"/api/v1/history/exchange/offer":        {group: groupOpen},
	"/api/v1/history/exchange/request":      {group: groupOpen},
	"/api/v1/history/exchange/deliver":      {group: groupOpen},
	"/api/v1/history/exchange/buffer":       {group: groupOpen},
	"/api/v1/backup/status":                 {group: groupOpen},
	"/api/v1/backup/settings":               {group: groupOpen},
	"/api/v1/backup/archives":               {group: groupOpen},
	"/api/v1/backup/archives/":              {group: groupOpen},
	"/api/v1/backup/job":                    {group: groupOpen},
	"/api/v1/backup/import":                 {group: groupOpen},
	"/api/v1/backup/import/unlock":          {group: groupOpen},
	"/api/v1/backup/import/apply":           {group: groupOpen},
	"/api/v1/backup/import/result":          {group: groupOpen},
	"/api/v1/storage/status":                {group: groupOpen, feature: features.Storage},
	"/api/v1/storage/recheck":               {group: groupOpen, feature: features.Storage},
	"/api/v1/storage/drives":                {group: groupOpen, feature: features.Storage},
	"/api/v1/storage/setup":                 {group: groupOpen, feature: features.Storage},
	"/api/v1/storage/fallback":              {group: groupOpen, feature: features.Storage},
	"/api/v1/storage/remove":                {group: groupOpen, feature: features.Storage},
	"/api/v1/storage/replace":               {group: groupOpen, feature: features.Storage},
	"/api/v1/performance/apply":             {group: groupOpen},
	"/api/v1/learning/reset":                {group: groupOpen},
	"/api/v1/performance/rollback":          {group: groupOpen},

	// anyView
	"/api/v1/events":                           {group: groupAnyView},
	"/api/v1/devices":                          {group: groupAnyView},
	"/api/v1/devices/switches":                 {group: groupAnyView},
	"/api/v1/devices/ignored":                  {group: groupAnyView},
	"/api/v1/devices/":                         {group: groupAnyView},
	"/api/v1/entities/":                        {group: groupAnyView},
	"/api/v1/energy":                           {group: groupAnyView},
	"/api/v1/energy/roles":                     {group: groupAnyView},
	"/api/v1/energy/chains":                    {group: groupAnyView},
	"/api/v1/energy/chains/":                   {group: groupAnyView},
	"/api/v1/energy/chain-suggestions":         {group: groupAnyView},
	"/api/v1/energy/chain-suggestions/dismiss": {group: groupAnyView},
	"/api/v1/energy/stats":                     {group: groupAnyView},
	"/api/v1/energy/stats/hours":               {group: groupAnyView},
	"/api/v1/energy/category-references":       {group: groupAnyView},
	// history.js calls the interpretation with the history page's view_history
	// alone, so it cannot be bound to view_energy.
	"/api/v1/energy/interpretation":   {group: groupAnyView},
	"/api/v1/history/entities":        {group: groupAnyView},
	"/api/v1/device/map":              {group: groupAnyView},
	"/api/v1/device/map/":             {group: groupAnyView},
	"/api/v1/device/icons":            {group: groupAnyView},
	"/api/v1/device/prefs":            {group: groupAnyView},
	"/api/v1/device/prefs/":           {group: groupAnyView},
	"/api/v1/automation/notification": {group: groupAnyView},

	// page
	"/api/v1/discovery":                    {group: groupPage, view: auth.RoleViewDiagnostics},
	"/api/v1/discovery/summary":            {group: groupPage, view: auth.RoleViewDiagnostics},
	"/api/v1/diagnostics":                  {group: groupPage, view: auth.RoleViewDiagnostics},
	"/api/v1/diagnostics/rules":            {group: groupPage, view: auth.RoleViewDiagnostics},
	"/api/v1/diagnostics/health":           {group: groupPage, view: auth.RoleViewDiagnostics},
	"/api/v1/performance":                  {group: groupPage, view: auth.RoleViewDiagnostics},
	"/api/v1/topics":                       {group: groupPage, feature: features.DeviceServices, view: auth.RoleViewConfig},
	"/api/v1/topics/samples":               {group: groupPage, feature: features.DeviceServices, view: auth.RoleViewConfig},
	"/api/v1/shelly/presets":               {group: groupPage, feature: features.DeviceServices, view: auth.RoleViewConfig},
	"/api/v1/configurations":               {group: groupPage, feature: features.DeviceServices, view: auth.RoleViewConfig},
	"/api/v1/configurations/":              {group: groupPage, resolve: configurationView},
	"/api/v1/automation/history":           {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automation/state":             {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automation/test-result":       {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/test":             {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/history/":         {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/findings":         {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/findings/ignore":  {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/findings/preview": {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/suggestions":      {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/suggestions/":     {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/automations/learned":          {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/monitoring":                   {group: groupPage, view: auth.RoleViewMonitoring},
	"/api/v1/monitoring/ack":               {group: groupPage, view: auth.RoleViewMonitoring},
	"/api/v1/monitoring/forecast":          {group: groupPage, view: auth.RoleViewMonitoring},
	"/api/v1/learning/status":              {group: groupPage, view: auth.RoleViewAutomations},
	"/api/v1/energy/":                      {group: groupPage, view: auth.RoleViewEnergy},
	"/api/v1/energy/stats/chains":          {group: groupPage, view: auth.RoleViewStats},
	"/api/v1/energy/efficiency":            {group: groupPage, view: auth.RoleViewEfficiency},
	"/api/v1/layout":                       {group: groupPage, view: auth.RoleViewOverview},
	"/api/v1/layout/":                      {group: groupPage, view: auth.RoleViewOverview},
}

// configurationView gives the view permission of /api/v1/configurations/{name}:
// the automation rules need view_automations, every other configuration view_config.
func configurationView(r *http.Request) string {
	name := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/api/v1/configurations/"), "/", 2)[0]
	if name == "automation_rules" {
		return auth.RoleViewAutomations
	}
	return auth.RoleViewConfig
}

// routeRegistrar is the part of a mux that route tables register into.
type routeRegistrar interface {
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
	Handle(string, http.Handler)
}

// guardedMux registers routes only when routeTable names their access group,
// so a new route cannot ship without a decision about who may view it.
type guardedMux struct {
	mux      *http.ServeMux
	patterns []string
	features features.Set
}

// HandleFunc registers handler under pattern, behind its view gate.
func (g *guardedMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	g.Handle(pattern, http.HandlerFunc(handler))
}

// Handle registers handler under pattern, behind its view gate. A route whose
// feature the node lacks answers featureMissing instead, before any view gate.
// It panics when pattern has no entry in routeTable.
func (g *guardedMux) Handle(pattern string, handler http.Handler) {
	access, ok := routeTable[pattern]
	if !ok {
		panic("httpapi: route without access group: " + pattern)
	}
	g.patterns = append(g.patterns, pattern)
	switch {
	case access.feature != "" && !g.features.Has(access.feature):
		handler = http.HandlerFunc(featureMissing)
	case access.group != groupOpen:
		handler = viewGate(access, handler)
	}
	g.mux.Handle(pattern, handler)
}

// featureMissing answers a request for a function this form does not offer.
func featureMissing(w http.ResponseWriter, r *http.Request) {
	writeErrorKey(w, http.StatusNotFound, "feature_not_available", "error.feature_not_available", nil, "Diese Funktion gibt es in dieser Form von Energy Node nicht.")
}

// availablePatterns reports for every routeTable pattern whether the feature
// set offers it.
func availablePatterns(set features.Set) map[string]bool {
	out := make(map[string]bool, len(routeTable))
	for pattern, access := range routeTable {
		out[pattern] = access.feature == "" || set.Has(access.feature)
	}
	return out
}

// ServeMux returns the mux with every route registered through g.
func (g *guardedMux) ServeMux() *http.ServeMux {
	return g.mux
}

// viewGate lets a request through when its user may view the route. Without a
// user in the context no gate applies, as before accounts existed.
func viewGate(access routeAccess, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.UserFromContext(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		allowed := true
		switch access.group {
		case groupAnyView:
			allowed = auth.HasAnyView(user)
		case groupPage:
			view := access.view
			if access.resolve != nil {
				view = access.resolve(r)
			}
			allowed = auth.HasRole(user, view)
		}
		if !allowed {
			writeErrorKey(w, http.StatusForbidden, "view_forbidden", "error.view_forbidden", nil, "Für diese Seite fehlt die Berechtigung zum Ansehen.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
