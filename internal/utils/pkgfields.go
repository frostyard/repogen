package utils

import "github.com/frostyard/repogen/internal/models"

// ApplyPackageField stores value in the Package field that a .PKGINFO key names
// for the keys the APK and Pacman parsers share: pkgname, pkgver, arch,
// pkgdesc, url and license. It reports whether it handled the key; a caller
// keeps its own handling for every other key. The caller has already split the
// line and trimmed the key and value, so the trimming and separator rules stay
// with the format that has them.
func ApplyPackageField(pkg *models.Package, key, value string) bool {
	switch key {
	case "pkgname":
		pkg.Name = value
	case "pkgver":
		pkg.Version = value
	case "arch":
		pkg.Architecture = value
	case "pkgdesc":
		pkg.Description = value
	case "url":
		pkg.Homepage = value
	case "license":
		pkg.License = value
	default:
		return false
	}
	return true
}
