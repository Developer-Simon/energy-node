package httpapi

import (
	"slices"
	"sync"
)

// RestartLedger merkt sich die Dienste, deren gespeicherte Änderung erst nach
// einem Neustart greift. Die Einstellungsseite liest die Liste über GET, damit
// der Hinweis auch nach einem Neuladen der Seite bleibt. Ein nil-Ledger ist
// erlaubt und merkt sich nichts.
type RestartLedger struct {
	mu      sync.Mutex
	pending map[string]struct{}
}

// NewRestartLedger liefert ein leeres Ledger.
func NewRestartLedger() *RestartLedger {
	return &RestartLedger{pending: map[string]struct{}{}}
}

// Add merkt die Ziele als ausstehenden Neustart.
func (l *RestartLedger) Add(targets ...string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, target := range targets {
		l.pending[target] = struct{}{}
	}
}

// Done entfernt die Ziele, deren Neustart erledigt ist.
func (l *RestartLedger) Done(targets ...string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, target := range targets {
		delete(l.pending, target)
	}
}

// Pending liefert die ausstehenden Ziele sortiert. Nie nil, damit JSON []
// statt null schreibt.
func (l *RestartLedger) Pending() []string {
	out := []string{}
	if l == nil {
		return out
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for target := range l.pending {
		out = append(out, target)
	}
	slices.Sort(out)
	return out
}
