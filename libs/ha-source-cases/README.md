# Gemeinsame Testfälle für die Home-Assistant-Quelle

Diese Dateien beschreiben das Verhalten der Home-Assistant-Quelle (Entitäten
auf MQTT-Discovery abbilden, Zustände lesen, Schaltbefehle übersetzen). Sie
werden vom Go-Test `dashboard/internal/hasource/model_test.go` gelesen und sind
dafür gedacht, dass ein Python-Teil dieselben Fälle ebenfalls prüft.

Jede Datei ist eine JSON-Liste von Objekten mit den Feldern:

- `name`: Name des Falls, frei wählbar, eindeutig in der Datei
- die Eingabe (je nach Datei, siehe unten)
- `want`: das erwartete Ergebnis. Es werden nur die Felder geprüft, die in
  `want` stehen. Ein leerer Text `""` bedeutet ausdrücklich „leer“.

Dateien:

- `mapping.json`: Eingabe `entity_id`, `state`, `attributes`, `device_name`.
  `want` mit `supported: false` heißt, dass die Domäne nicht unterstützt wird.
- `payload.json`: Eingabe `state`. `want` mit `available`, `has_value`, `value`.
- `service.json`: Eingabe `entity_id`, `payload`. `want` mit `domain`,
  `service`, `data` oder `error: true`.
- `merge.json`: Eingabe `states` (entity_id zu Zustandstext) und `event`
  (ein subscribe_entities-Ereignis). `want` mit `states`, `changed` und
  `removed`. In `want.states` heißt `null`, dass die Entität nicht mehr
  vorhanden sein darf. Verglichen wird nur der Zustandstext.
- `suggest.json`: Eingabe `classes`, optional `device` und `devices`. Das
  Ergebnis ist `true`, wenn die Klassen vorgeschlagen werden und das Gerät
  kein eigenes Gerät ist. `want` ist ein Wahrheitswert.

Regel: Fall ändern heißt Go und Python im selben PR ändern. Ein neuer Fall
braucht die Änderung in beiden Implementierungen.
