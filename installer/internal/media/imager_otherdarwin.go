//go:build !darwin

package media

// LocateMacImager reports no imager outside macOS.
func LocateMacImager() (Imager, bool) {
	return Imager{}, false
}
