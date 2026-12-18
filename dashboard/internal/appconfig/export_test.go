package appconfig

// ResetSecretPathsForTest stellt die erlaubten Secret-Pfade auf den
// Ausgangszustand zurueck.
func ResetSecretPathsForTest() {
	secretPathPrefixes = []string{"/etc/energy-node/", "/etc/energy-node-dashboard/"}
}
