# Energy Node

Energy Node zeigt die Energiebilanz deines Hauses, Statistiken und Automationen direkt in Home Assistant.

## Stufe

Diese Version ist experimentell. Sie zeigt den Stand der Entwicklung und kann sich noch ändern.

## Voraussetzungen

- Das Mosquitto-Add-on muss installiert sein. Geräte sprechen nur über MQTT mit dem Energy Node.
- Geräte aus anderen Home-Assistant-Integrationen fehlen in dieser Stufe. Sie tauchen im Energy Node nicht auf.

## Datenfluss

Die Daten fließen nur in Richtung Energy Node. Nichts geht zurück nach Home Assistant.

## Anmeldung

Die Admin-Rechte im Energy Node folgen den Admin-Rechten in Home Assistant. Falls das nicht greift, trage die Benutzer in `admin_users` ein. Das ist der Rückweg.

Im Add-on gibt es keine eigene Benutzerverwaltung. Home-Assistant-Administratoren bekommen deshalb alle Rechte, auch Systemaktionen, Backup und MQTT-Einstellungen.

## Seitenleiste

Die Option `panel_admin` legt fest, ob der Eintrag in der Seitenleiste nur für Admins sichtbar ist. Nach einer Änderung von `panel_admin` schalte „In Seitenleiste anzeigen“ aus und wieder ein, damit die Änderung wirkt.

## Dokumentation

Die Seiten des Energy Node sind in der [Dokumentation von Energy Node](https://developer-simon.github.io/energy-node/) beschrieben. Eine eigene Seite für das Add-on gibt es noch nicht.
