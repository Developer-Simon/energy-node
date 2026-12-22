package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
)

// readEvent liest ein SSE-Ereignis (event:-Zeile plus data:-Zeile) vom
// Strom. Leerzeilen trennen die Ereignisse. Kommt innerhalb von fuenf
// Sekunden kein Ereignis, schlaegt der Test fehl statt zu haengen.
func readEvent(t *testing.T, reader *bufio.Reader) (string, map[string]any) {
	t.Helper()
	type result struct {
		event   string
		payload map[string]any
		err     error
	}
	done := make(chan result, 1)
	go func() {
		event, payload, err := nextEvent(reader)
		done <- result{event, payload, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("Strom: %v", r.err)
		}
		return r.event, r.payload
	case <-time.After(5 * time.Second):
		t.Fatal("kein Ereignis innerhalb von 5 s")
		return "", nil
	}
}

// nextEvent liest das naechste Ereignis ohne Frist; readEvent setzt die Frist.
func nextEvent(reader *bufio.Reader) (string, map[string]any, error) {
	event := ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", nil, err
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			payload := map[string]any{}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload); err != nil {
				return "", nil, err
			}
			return event, payload, nil
		}
	}
}

func exchangeServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	newHistoryExchange(nil).routes(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// joinStream oeffnet einen SSE-Strom, liest das hello und liefert die
// eigene Peer-Kennung samt Reader.
func joinStream(t *testing.T, server *httptest.Server) (string, *bufio.Reader, func()) {
	t.Helper()
	response, err := http.Get(server.URL + "/api/v1/history/exchange/stream")
	if err != nil {
		t.Fatalf("Strom nicht erreichbar: %v", err)
	}
	if got := response.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
	// Caddy (auch 2.6.2) komprimiert eine Antwort nur, solange sie kein
	// Content-Encoding traegt. Ein komprimierter Strom blieb dort leer, siehe
	// sseNoCompression.
	if got := response.Header.Get("Content-Encoding"); got != "identity" {
		response.Body.Close()
		t.Fatalf("Content-Encoding = %q, want identity", got)
	}
	if got := response.Header.Get("Cache-Control"); !strings.Contains(got, "no-transform") {
		response.Body.Close()
		t.Fatalf("Cache-Control = %q, want no-transform", got)
	}
	reader := bufio.NewReader(response.Body)
	event, payload := readEvent(t, reader)
	if event != "hello" {
		t.Fatalf("erstes Ereignis = %q, want hello", event)
	}
	id, _ := payload["peer_id"].(string)
	if id == "" {
		t.Fatal("hello ohne peer_id")
	}
	return id, reader, func() { response.Body.Close() }
}

func post(t *testing.T, server *httptest.Server, path string, body any) int {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(server.URL+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func TestExchangeAnkuendigungNenntProtokollUndGrenzen(t *testing.T) {
	server := exchangeServer(t)
	response, err := http.Get(server.URL + "/api/v1/history/exchange")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var announced struct {
		Protocol          int      `json:"protocol"`
		Tiers             []string `json:"tiers"`
		MaxRowsPerDeliver int      `json:"max_rows_per_deliver"`
		MaxRowsPerRequest int      `json:"max_rows_per_request"`
		Buffer            struct {
			Tier           string `json:"tier"`
			RetentionHours int    `json:"retention_hours"`
		} `json:"buffer"`
	}
	if err := json.NewDecoder(response.Body).Decode(&announced); err != nil {
		t.Fatal(err)
	}
	if announced.Protocol != exchangeProtocolVersion {
		t.Fatalf("protocol = %d, want %d", announced.Protocol, exchangeProtocolVersion)
	}
	if len(announced.Tiers) != 3 || announced.Tiers[0] != "1m" || announced.Tiers[1] != "5m" || announced.Tiers[2] != "1h" {
		t.Fatalf("tiers = %v, want [1m 5m 1h] - die Rohstufe wird nie getauscht", announced.Tiers)
	}
	if announced.MaxRowsPerDeliver != maxRowsPerDeliver || announced.MaxRowsPerRequest != maxRowsPerRequest {
		t.Fatalf("Grenzen falsch angekuendigt: %+v", announced)
	}
	if announced.Buffer.Tier != "1m" || announced.Buffer.RetentionHours != bufferRetentionHours {
		t.Fatalf("Puffer falsch angekuendigt: %+v", announced.Buffer)
	}
}

func TestStreamLiefertHelloMitPeerListe(t *testing.T) {
	server := exchangeServer(t)
	first, _, closeFirst := joinStream(t, server)
	defer closeFirst()
	_, secondReader, closeSecond := joinStream(t, server)
	defer closeSecond()
	_ = secondReader
	if first == "" {
		t.Fatal("keine Kennung vergeben")
	}
}

func TestAngebotErreichtDenAnderenPeerNichtDenAbsender(t *testing.T) {
	server := exchangeServer(t)
	sender, senderReader, closeSender := joinStream(t, server)
	defer closeSender()
	_, otherReader, closeOther := joinStream(t, server)
	defer closeOther()

	// Der zweite Beitritt loest beim ersten ein Angebot des Servers und ein
	// peer-joined aus; hier zaehlt nur, dass das eigene Angebot ankommt.
	coverage := map[string]any{"1m": map[string]any{"role:pv": map[string]any{"from": 0, "step": 3600000, "n": []int{60}}}}
	if code := post(t, server, "/api/v1/history/exchange/offer", map[string]any{"peer": sender, "coverage": coverage}); code != http.StatusNoContent {
		t.Fatalf("offer = %d, want 204", code)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		event, payload := readEvent(t, otherReader)
		if event != "offer" {
			continue
		}
		if payload["peer"] != sender {
			t.Fatalf("Angebot von %v, want %v", payload["peer"], sender)
		}
		if _, labelled := payload["label"]; labelled {
			t.Fatalf("Angebot ohne Bezeichnung traegt label: %v", payload)
		}
		_ = senderReader
		return
	}
	t.Fatal("Angebot kam beim anderen Peer nicht an")
}

func TestNachfrageWirdAnGenauDenZielpeerDurchgereicht(t *testing.T) {
	server := exchangeServer(t)
	asker, _, closeAsker := joinStream(t, server)
	defer closeAsker()
	target, targetReader, closeTarget := joinStream(t, server)
	defer closeTarget()

	body := map[string]any{
		"peer": asker, "to": target, "req_id": "r1",
		"tier": "1m", "series": "role:pv", "ranges": [][2]int64{{1000, 2000}},
	}
	if code := post(t, server, "/api/v1/history/exchange/request", body); code != http.StatusNoContent {
		t.Fatalf("request = %d, want 204", code)
	}
	for {
		event, payload := readEvent(t, targetReader)
		if event != "request" {
			continue
		}
		if payload["req_id"] != "r1" || payload["peer"] != asker || payload["series"] != "role:pv" {
			t.Fatalf("Nachfrage falsch durchgereicht: %+v", payload)
		}
		return
	}
}

func TestNachfrageAnUnbekanntenPeerWirdAbgelehnt(t *testing.T) {
	server := exchangeServer(t)
	asker, _, closeAsker := joinStream(t, server)
	defer closeAsker()
	body := map[string]any{"peer": asker, "to": "p-gibtesnicht", "req_id": "r1", "tier": "1m", "series": "role:pv", "ranges": [][2]int64{{0, 1}}}
	if code := post(t, server, "/api/v1/history/exchange/request", body); code != http.StatusNotFound {
		t.Fatalf("request an unbekannten Peer = %d, want 404", code)
	}
}

func TestNachrichtMitUnbekannterAbsenderkennungWirdAbgelehnt(t *testing.T) {
	server := exchangeServer(t)
	body := map[string]any{"peer": "p-fremd", "coverage": map[string]any{}}
	if code := post(t, server, "/api/v1/history/exchange/offer", body); code != http.StatusForbidden {
		t.Fatalf("offer mit fremder Kennung = %d, want 403", code)
	}
}

func TestLieferungErreichtDenAnfrager(t *testing.T) {
	server := exchangeServer(t)
	asker, askerReader, closeAsker := joinStream(t, server)
	defer closeAsker()
	target, _, closeTarget := joinStream(t, server)
	defer closeTarget()

	body := map[string]any{
		"peer": target, "to": asker, "req_id": "r1", "seq": 0, "final": true, "tier": "1m",
		"rows": []map[string]any{{"series": "role:pv", "ts": 1000, "min": 1, "max": 3, "avg": 2, "n": 60, "u": "W"}},
	}
	if code := post(t, server, "/api/v1/history/exchange/deliver", body); code != http.StatusNoContent {
		t.Fatalf("deliver = %d, want 204", code)
	}
	for {
		event, payload := readEvent(t, askerReader)
		if event != "deliver" {
			continue
		}
		if payload["req_id"] != "r1" || payload["final"] != true {
			t.Fatalf("Lieferung falsch durchgereicht: %+v", payload)
		}
		rows, _ := payload["rows"].([]any)
		if len(rows) != 1 {
			t.Fatalf("rows = %v", rows)
		}
		return
	}
}

func TestLieferungUeberDerSatzgrenzeWirdAbgelehnt(t *testing.T) {
	server := exchangeServer(t)
	asker, _, closeAsker := joinStream(t, server)
	defer closeAsker()
	target, _, closeTarget := joinStream(t, server)
	defer closeTarget()

	rows := make([]map[string]any, maxRowsPerDeliver+1)
	for index := range rows {
		rows[index] = map[string]any{"series": "role:pv", "ts": index, "min": 1, "max": 1, "avg": 1, "n": 1}
	}
	body := map[string]any{"peer": target, "to": asker, "req_id": "r1", "seq": 0, "final": true, "tier": "1m", "rows": rows}
	if code := post(t, server, "/api/v1/history/exchange/deliver", body); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("zu grosse Lieferung = %d, want 413", code)
	}
}

func TestLieferungMitRohstufeWirdAbgelehnt(t *testing.T) {
	server := exchangeServer(t)
	asker, _, closeAsker := joinStream(t, server)
	defer closeAsker()
	target, _, closeTarget := joinStream(t, server)
	defer closeTarget()

	body := map[string]any{
		"peer": target, "to": asker, "req_id": "r1", "seq": 0, "final": true, "tier": "raw",
		"rows": []map[string]any{{"series": "role:pv", "ts": 1000, "min": 1, "max": 3, "avg": 2, "n": 1, "u": "W"}},
	}
	if code := post(t, server, "/api/v1/history/exchange/deliver", body); code != http.StatusBadRequest {
		t.Fatalf("deliver mit tier=raw = %d, want 400 - die Rohstufe wird nie getauscht", code)
	}
}

func TestPufferMeldetSichNachDemBeitrittMitEigenemAngebot(t *testing.T) {
	server := exchangeServer(t)
	filler, _, closeFiller := joinStream(t, server)
	defer closeFiller()

	now := time.Now().UnixMilli()
	rows := []map[string]any{{"series": "role:pv", "ts": now - 120000, "min": 1, "max": 1, "avg": 1, "n": 60, "u": "W"}}
	if code := post(t, server, "/api/v1/history/exchange/buffer", map[string]any{"peer": filler, "rows": rows}); code != http.StatusNoContent {
		t.Fatalf("buffer = %d, want 204", code)
	}

	_, newcomerReader, closeNewcomer := joinStream(t, server)
	defer closeNewcomer()
	for {
		event, payload := readEvent(t, newcomerReader)
		if event != "offer" {
			continue
		}
		if payload["peer"] != "server" {
			continue
		}
		coverage, _ := payload["coverage"].(map[string]any)
		minute, _ := coverage["1m"].(map[string]any)
		if _, ok := minute["role:pv"]; !ok {
			t.Fatalf("Server-Angebot ohne role:pv: %+v", coverage)
		}
		return
	}
}

func TestNachfrageAnDenServerWirdAusDemPufferBeantwortet(t *testing.T) {
	server := exchangeServer(t)
	asker, askerReader, closeAsker := joinStream(t, server)
	defer closeAsker()

	now := time.Now().UnixMilli()
	stamp := now - 120000
	rows := []map[string]any{{"series": "role:pv", "ts": stamp, "min": 1, "max": 3, "avg": 2, "n": 60, "u": "W"}}
	post(t, server, "/api/v1/history/exchange/buffer", map[string]any{"peer": asker, "rows": rows})

	body := map[string]any{
		"peer": asker, "to": "server", "req_id": "r9", "tier": "1m", "series": "role:pv",
		"ranges": [][2]int64{{stamp - 1000, stamp + 1000}},
	}
	if code := post(t, server, "/api/v1/history/exchange/request", body); code != http.StatusNoContent {
		t.Fatalf("request an server = %d, want 204", code)
	}
	for {
		event, payload := readEvent(t, askerReader)
		if event != "deliver" {
			continue
		}
		if payload["peer"] != "server" || payload["req_id"] != "r9" {
			continue
		}
		delivered, _ := payload["rows"].([]any)
		if len(delivered) != 1 {
			t.Fatalf("Puffer lieferte %d Saetze, want 1", len(delivered))
		}
		return
	}
}

func TestNichtErlaubteMethodenWerdenAbgewiesen(t *testing.T) {
	server := exchangeServer(t)
	response, err := http.Get(server.URL + "/api/v1/history/exchange/offer")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET auf /offer = %d, want 405", response.StatusCode)
	}
}

func TestAngebotTraegtDieBezeichnungDesAbsenders(t *testing.T) {
	server := exchangeServer(t)
	sender, _, closeSender := joinStream(t, server)
	defer closeSender()
	_, otherReader, closeOther := joinStream(t, server)
	defer closeOther()

	coverage := map[string]any{"1m": map[string]any{"role:pv": map[string]any{"from": 0, "step": 3600000, "n": []int{60}}}}
	body := map[string]any{"peer": sender, "label": "Home Assistant", "coverage": coverage}
	if code := post(t, server, "/api/v1/history/exchange/offer", body); code != http.StatusNoContent {
		t.Fatalf("offer = %d, want 204", code)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		event, payload := readEvent(t, otherReader)
		if event != "offer" || payload["peer"] != sender {
			continue
		}
		if payload["label"] != "Home Assistant" {
			t.Fatalf("label = %v, want Home Assistant", payload["label"])
		}
		return
	}
	t.Fatal("Angebot kam beim anderen Peer nicht an")
}

func TestAngebotMitZuLangerBezeichnungWirdAbgelehnt(t *testing.T) {
	server := exchangeServer(t)
	sender, _, closeSender := joinStream(t, server)
	defer closeSender()
	body := map[string]any{"peer": sender, "label": strings.Repeat("ä", maxOfferLabelRunes+1), "coverage": map[string]any{}}
	if code := post(t, server, "/api/v1/history/exchange/offer", body); code != http.StatusBadRequest {
		t.Fatalf("offer = %d, want 400", code)
	}
}

// inProcessExchange startet den Austausch mit Stream- und Nachfrage-Routen
// und liefert ihn zusammen mit dem HTTP-Server, damit ein Browser beitreten
// kann.
func inProcessExchange(t *testing.T) (*historyExchange, *httptest.Server) {
	t.Helper()
	x := newHistoryExchange(nil)
	mux := http.NewServeMux()
	x.routes(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return x, server
}

// awaitEvent liest den Strom, bis ein Ereignis des Namens mit passendem
// Inhalt kommt. Andere Ereignisse werden uebersprungen.
func awaitEvent(t *testing.T, reader *bufio.Reader, name string, match func(map[string]any) bool) map[string]any {
	t.Helper()
	for {
		event, payload := readEvent(t, reader)
		if event == name && (match == nil || match(payload)) {
			return payload
		}
	}
}

func TestInProcessPeerOfferReachesBrowser(t *testing.T) {
	x, server := inProcessExchange(t)
	_, browserReader, closeBrowser := joinStream(t, server)
	defer closeBrowser()

	id, _, leave := x.Join()
	defer leave()
	browsers := map[string]map[string]historyexchange.Census{
		"1m": {"role:pv": {From: 0, Step: 3600000, N: []int{60}}},
	}
	x.Offer(id, "Home Assistant", browsers, nil)

	payload := awaitEvent(t, browserReader, "offer", func(p map[string]any) bool { return p["peer"] == id })
	if payload["label"] != "Home Assistant" || payload["kind"] != "companion" {
		t.Fatalf("Angebot des Peers falsch: %+v", payload)
	}
}

func TestInProcessLearnOfferStaysPrivate(t *testing.T) {
	x, server := inProcessExchange(t)
	learn := &fakeLearnPeer{}
	x.attachLearn(learn)
	_, browserReader, closeBrowser := joinStream(t, server)
	defer closeBrowser()

	id, _, leave := x.Join()
	defer leave()
	learnCoverage := map[string]map[string]historyexchange.Census{
		"1m": {"role:pv": {From: 0, Step: 3600000, N: []int{60}}},
	}
	x.Offer(id, "Home Assistant", nil, learnCoverage)

	learn.mu.Lock()
	gotLearn := len(learn.offers)
	learn.mu.Unlock()
	if gotLearn != 1 {
		t.Fatalf("Lernfunktionen haben %d Angebote, want 1", gotLearn)
	}

	// Ein Browser-Angebot danach dient als Taktgeber: kommt zuerst es und
	// nicht das Lern-Angebot, ist das Lern-Angebot nie hinausgegangen.
	marker := map[string]map[string]historyexchange.Census{
		"1m": {"role:marker": {From: 0, Step: 3600000, N: []int{1}}},
	}
	x.Offer(id, "Home Assistant", marker, nil)
	payload := awaitEvent(t, browserReader, "offer", func(p map[string]any) bool { return p["peer"] == id })
	coverage, _ := payload["coverage"].(map[string]any)
	minute, _ := coverage["1m"].(map[string]any)
	if _, ok := minute["role:marker"]; !ok {
		t.Fatalf("erstes Angebot im Strom ist nicht das Browser-Angebot: %+v", coverage)
	}
}

func TestInProcessPeerAnswersRequest(t *testing.T) {
	x, server := inProcessExchange(t)
	asker, askerReader, closeAsker := joinStream(t, server)
	defer closeAsker()

	id, in, leave := x.Join()
	defer leave()

	body := map[string]any{
		"peer": asker, "to": id, "req_id": "r1",
		"tier": "1m", "series": "role:pv", "ranges": [][2]int64{{1000, 2000}},
	}
	if code := post(t, server, "/api/v1/history/exchange/request", body); code != http.StatusNoContent {
		t.Fatalf("request = %d, want 204", code)
	}
	select {
	case msg, open := <-in:
		if !open || msg.Event != "request" {
			t.Fatalf("Nachfrage kam als %q (offen %v), want request", msg.Event, open)
		}
		var payload map[string]any
		if err := json.Unmarshal(msg.Data, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["req_id"] != "r1" || payload["peer"] != asker {
			t.Fatalf("Nachfrage falsch zugestellt: %+v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Nachfrage erreichte den Peer nicht")
	}

	rows := []historyexchange.Row{{Series: "role:pv", TS: 1000, Min: 1, Max: 3, Avg: 2, N: 60, U: "W"}}
	if !x.Deliver(id, asker, "r1", "1m", 0, rows, true) {
		t.Fatal("Deliver an den Browser meldete Peer weg")
	}
	payload := awaitEvent(t, askerReader, "deliver", func(p map[string]any) bool { return p["req_id"] == "r1" })
	if payload["peer"] != id || payload["final"] != true {
		t.Fatalf("Lieferung falsch durchgereicht: %+v", payload)
	}
}

func TestInProcessDeliverToLearn(t *testing.T) {
	x, _ := inProcessExchange(t)
	learn := &fakeLearnPeer{}
	x.attachLearn(learn)

	id, _, leave := x.Join()
	defer leave()
	rows := []historyexchange.Row{{Series: "role:pv", TS: 1000, Min: 1, Max: 1, Avg: 1, N: 1, U: "W"}}
	if !x.Deliver(id, historyexchange.LearnPeerID, "r2", "1m", 0, rows, true) {
		t.Fatal("Lieferung an die Lernfunktionen wurde abgelehnt")
	}
	learn.mu.Lock()
	defer learn.mu.Unlock()
	if len(learn.tiers) != 1 || learn.tiers[0] != "1m" || len(learn.delivers) != 1 || !learn.final {
		t.Fatalf("Lernfunktionen haben falsch empfangen: tiers=%v rows=%d final=%v", learn.tiers, len(learn.delivers), learn.final)
	}
}

func TestInProcessJoinAnnouncesOnce(t *testing.T) {
	x, server := inProcessExchange(t)
	_, browserReader, closeBrowser := joinStream(t, server)
	defer closeBrowser()

	id, _, leave := x.Join()
	awaitEvent(t, browserReader, "peer-joined", func(p map[string]any) bool { return p["peer"] == id })
	leave()
	awaitEvent(t, browserReader, "peer-left", func(p map[string]any) bool { return p["peer"] == id })
	leave()
	if x.hub.Has(id) {
		t.Fatal("Peer nach dem Austritt noch im Hub")
	}

	// Ein zweiter Beitritt muss als naechstes Ereignis kommen. Ein doppeltes
	// peer-left vor ihm faellt hier auf.
	other, _, closeOther := joinStream(t, server)
	defer closeOther()
	payload := awaitEvent(t, browserReader, "peer-joined", nil)
	if payload["peer"] != other {
		t.Fatalf("naechstes Ereignis ist peer-joined von %v, want %v (doppeltes peer-left?)", payload["peer"], other)
	}
}

func TestInProcessOfferWithoutBrowsersSendsNothing(t *testing.T) {
	x, server := inProcessExchange(t)
	_, browserReader, closeBrowser := joinStream(t, server)
	defer closeBrowser()

	id, _, leave := x.Join()
	defer leave()
	x.Offer(id, "Home Assistant", nil, nil)
	x.Offer(id, "Home Assistant", historyexchange.Coverage{}, nil)

	marker := historyexchange.Coverage{
		"1m": {"role:marker": {From: 0, Step: 3600000, N: []int{1}}},
	}
	x.Offer(id, "Home Assistant", marker, nil)
	payload := awaitEvent(t, browserReader, "offer", func(p map[string]any) bool { return p["peer"] == id })
	coverage, _ := payload["coverage"].(map[string]any)
	minute, _ := coverage["1m"].(map[string]any)
	if _, ok := minute["role:marker"]; !ok {
		t.Fatalf("leeres Angebot ist hinausgegangen, erstes Angebot: %+v", coverage)
	}
}
