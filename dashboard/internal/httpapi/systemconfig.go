package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/localize"
	"github.com/Developer-Simon/energy-node-dashboard/internal/schemaloc"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

// ConfigReloader schickt einem Dienst die Aufforderung, seine
// Konfiguration neu zu laden, und meldet das Ergebnis je Dienst.
type ConfigReloader interface {
	ReloadService(deviceID string) error
}

func handleSystemConfig(path, dataDir string, authManager *auth.Manager, reloader ConfigReloader, executor SystemActionExecutor, applyLive func(appconfig.Config), ledger *RestartLedger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			data, err := os.ReadFile(path)
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "config_unreadable", err)
				return
			}
			var document json.RawMessage = data
			revisions, _ := systemConfigRevisions(dataDir)
			writeJSONStatus(w, http.StatusOK, map[string]any{"config": document, "revisions": revisions, "restart_pending": ledger.Pending()})
		case http.MethodPut:
			if !requireHTTPS(w, r) {
				return
			}
			if !requireRole(w, r, authManager, "system_actions", "forbidden", "error.forbidden.system_config", "Konfiguration darf nur mit Systemrechten geändert werden") {
				return
			}
			if !requireCSRF(w, r, authManager) {
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			result, err := saveSystemConfig(r.Context(), systemConfigDeps{
				Path:      path,
				DataDir:   dataDir,
				Reloader:  reloader,
				Executor:  executor,
				ApplyLive: applyLive,
				Ledger:    ledger,
			}, body)
			if err != nil {
				var saveErr *saveError
				if errors.As(err, &saveErr) {
					writeErrorDetail(w, saveErr.Status, saveErr.Code, saveErr.Err)
					return
				}
				writeErrorDetail(w, http.StatusInternalServerError, "config_not_writable", err)
				return
			}
			writeJSONStatus(w, http.StatusOK, map[string]any{
				"config":           json.RawMessage(body),
				"restart_required": result.Restart,
				"reloaded":         result.Reloaded,
				"restart_pending":  ledger.Pending(),
			})
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Nur GET und PUT")
		}
	}
}

// writeLocalizedSchema serves a form schema with its titles and
// descriptions in the request's language. A schema that cannot be rewritten
// goes out unchanged: an English form beats no form.
func writeLocalizedSchema(w http.ResponseWriter, r *http.Request, schemaID string, raw []byte) {
	lang := localize.Resolve(r, schemaloc.Default.Languages())
	if localized, err := schemaloc.Default.Localize(schemaID, lang, raw); err == nil {
		raw = localized
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

// writeSystemConfig schreibt die config.json direkt und weicht nur bei einem
// Rechtefehler auf den privilegierten apply-app-config-Helper aus. Auf einer
// 0755-Box darf die Dienstgruppe im Verzeichnis keine Temp-Datei anlegen,
// dann installiert der root-eigene Helper die gestagete Datei. Ohne Executor
// (Dev- und Smoke-Laeufe) und bei allen anderen Fehlern bleibt es beim
// direkten Fehler.
func writeSystemConfig(ctx context.Context, path, dataDir string, body []byte, executor SystemActionExecutor) error {
	err := config.AtomicWrite(path, body, 0o664)
	if err == nil || executor == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	return systemactions.StageAndApplyAppConfig(ctx, executor, dataDir, body)
}

// handleSystemConfigSchema liefert das eingebettete config.schema.json, aus
// dem die Einstellungsseite ihr Formular fuer /etc/energy-node/config.json
// baut. Wie GET /api/v1/system/config nicht rollengeschuetzt - das Schema
// steht ohnehin im Quellcode.
// Titles and descriptions follow the request language (schemaloc).
func handleSystemConfigSchema() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Nur GET")
			return
		}
		writeLocalizedSchema(w, r, schemaloc.SystemSchemaID, appconfig.Schema())
	}
}

// systemConfigRevisions liefert die Liste der Revisions-Zeitstempel
// aus dem revisions/system-config Verzeichnis.
func systemConfigRevisions(dataDir string) ([]string, error) {
	revDir := filepath.Join(dataDir, "revisions", "system-config")
	entries, err := os.ReadDir(revDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	var revisions []string
	for _, entry := range entries {
		if !entry.IsDir() {
			revisions = append(revisions, entry.Name())
		}
	}
	sort.Strings(revisions)
	return revisions, nil
}

// writeSystemConfigRevision legt <dataDir>/revisions/system-config/<UTC-Zeitstempel>.json
// an und begrenzt auf 20 Revisionen. Nutzt die gleiche Logik wie
// config.Manager.writeRevisionLocked/pruneRevisionsLocked (config.go:398-424).
func writeSystemConfigRevision(dataDir string, data []byte) error {
	revDir := filepath.Join(dataDir, "revisions", "system-config")
	if err := os.MkdirAll(revDir, 0o755); err != nil {
		return err
	}

	// Zeitstempel im UTC-Format als Dateiname
	timestamp := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	revPath := filepath.Join(revDir, timestamp+".json")

	if err := config.AtomicWrite(revPath, data, 0o664); err != nil {
		return err
	}

	// Prune old revisions, keep max 20
	entries, err := os.ReadDir(revDir)
	if err != nil {
		return err
	}
	if len(entries) > 20 {
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name() < entries[j].Name()
		})
		for i := 0; i < len(entries)-20; i++ {
			_ = os.Remove(filepath.Join(revDir, entries[i].Name()))
		}
	}

	return nil
}
