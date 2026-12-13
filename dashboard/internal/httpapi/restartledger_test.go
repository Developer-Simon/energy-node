package httpapi

import (
	"reflect"
	"sync"
	"testing"
)

func TestRestartLedger(t *testing.T) {
	ledger := NewRestartLedger()
	if got := ledger.Pending(); got == nil || len(got) != 0 {
		t.Fatalf("Pending() = %#v, erwartet leere Liste ohne nil", got)
	}

	ledger.Add("shelly", "dashboard")
	ledger.Add("dashboard", "apsystems")
	if got, want := ledger.Pending(), []string{"apsystems", "dashboard", "shelly"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Pending() = %v, erwartet %v", got, want)
	}

	ledger.Done("dashboard")
	if got, want := ledger.Pending(), []string{"apsystems", "shelly"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("nach Done: Pending() = %v, erwartet %v", got, want)
	}

	var nilLedger *RestartLedger
	nilLedger.Add("dashboard")
	nilLedger.Done("dashboard")
	if got := nilLedger.Pending(); got == nil || len(got) != 0 {
		t.Fatalf("nil-Ledger: Pending() = %#v, erwartet leere Liste ohne nil", got)
	}
}

func TestRestartLedgerConcurrentUse(t *testing.T) {
	ledger := NewRestartLedger()
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ledger.Add("dashboard", "shelly")
			_ = ledger.Pending()
			ledger.Done("shelly")
		}()
	}
	wg.Wait()
	if got, want := ledger.Pending(), []string{"dashboard"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Pending() = %v, erwartet %v", got, want)
	}
}
