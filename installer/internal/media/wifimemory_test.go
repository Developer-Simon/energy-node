package media

import (
	"reflect"
	"testing"
	"time"
)

func TestWifiMemoryKeepsRecentNetworksAndBothBands(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	m := &WifiMemory{Now: func() time.Time { return now }}
	m.Merge([]WifiNetwork{
		{SSID: "Haus", Signal: 50, Band24: true},
		{SSID: "Nachbar", Signal: 30, Band24: true},
	})
	now = now.Add(time.Minute)
	got := m.Merge([]WifiNetwork{{SSID: "Haus", Signal: 80, Band5: true}})
	want := []WifiNetwork{
		{SSID: "Haus", Signal: 80, Band24: true, Band5: true},
		{SSID: "Nachbar", Signal: 30, Band24: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestWifiMemoryForgetsAfterFiveMinutes(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	m := &WifiMemory{Now: func() time.Time { return now }}
	m.Merge([]WifiNetwork{{SSID: "Alt", Signal: 50, Band24: true}})
	now = now.Add(6 * time.Minute)
	if got := m.Merge(nil); len(got) != 0 {
		t.Errorf("got %+v, want nothing", got)
	}
}

func TestWifiMemoryReturnsTheStrongestTen(t *testing.T) {
	m := &WifiMemory{}
	var nets []WifiNetwork
	for i := 0; i < 12; i++ {
		nets = append(nets, WifiNetwork{SSID: string(rune('a' + i)), Signal: i})
	}
	got := m.Merge(nets)
	if len(got) != 10 || got[0].SSID != "l" {
		t.Errorf("got %+v", got)
	}
}
