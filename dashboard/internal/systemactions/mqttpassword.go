package systemactions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
)

// ApplyMQTTPassword ist der Helper-Verb, der das Broker-Passwort aus der
// Staging-Datei nach /etc/energy-node/mqtt.pw installiert. Er nimmt kein Argument.
const ApplyMQTTPassword Action = "apply-mqtt-password"

// StagedMQTTPasswordName ist der Dateiname, unter dem das Dashboard das Passwort
// in data_dir ablegt. Der Helper-Verb apply-mqtt-password
// (dashboard/energy-node-dashboard-system-action) liest exakt diesen Pfad,
// beide Seiten muessen uebereinstimmen.
const StagedMQTTPasswordName = "mqtt-password.staged"

// mqttPasswordTarget ist das Ziel, fuer das der Helfer zustaendig ist. Tests
// ersetzen es durch einen Tempfad, damit kein echter Pfad beschrieben wird.
var mqttPasswordTarget = "/etc/energy-node/mqtt.pw"

// WriteMQTTPassword schreibt password direkt nach target. Scheitert das mit
// fs.ErrPermission und ist target der Pfad des Helfers, legt es das Passwort in
// data_dir ab und laesst den privilegierten Helper es installieren. Die Ablage
// wird in jedem Fall entfernt. Der Fehlertext nennt nie das Passwort.
func WriteMQTTPassword(ctx context.Context, exec ActionExecutor, dataDir, target, password string) error {
	if password == "" {
		return errors.New("Broker-Passwort ist leer")
	}
	err := config.AtomicWrite(target, []byte(password), 0o640)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrPermission) || target != mqttPasswordTarget {
		return fmt.Errorf("Broker-Passwort nicht schreibbar: %w", err)
	}
	if dataDir == "" {
		return errors.New("data_dir ist leer - keine Ablage fuer die Staging-Datei")
	}
	staged := filepath.Join(dataDir, StagedMQTTPasswordName)
	if err := config.AtomicWrite(staged, []byte(password), 0o600); err != nil {
		return fmt.Errorf("Staging-Datei %s nicht schreibbar: %w", staged, err)
	}
	defer os.Remove(staged)
	return exec.Execute(ctx, ApplyMQTTPassword)
}
