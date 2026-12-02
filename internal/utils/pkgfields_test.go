package utils

import (
	"testing"

	"github.com/frostyard/repogen/internal/models"
)

// mappedFields reads the six fields ApplyPackageField may set, in one string,
// so a test can tell that a call changed exactly one of them.
func mappedFields(pkg *models.Package) [6]string {
	return [6]string{pkg.Name, pkg.Version, pkg.Architecture, pkg.Description, pkg.Homepage, pkg.License}
}

// beforePackage is a package whose mapped fields all hold the same marker.
func beforePackage() *models.Package {
	marker := "before"
	return &models.Package{
		Name:         marker,
		Version:      marker,
		Architecture: marker,
		Description:  marker,
		Homepage:     marker,
		License:      marker,
		Metadata:     map[string]interface{}{},
	}
}

// TestApplyPackageFieldMapsEachSharedKey checks every shared key's exact
// destination: the value lands in its own field, every other mapped field keeps
// its value, and the key is reported as handled.
func TestApplyPackageFieldMapsEachSharedKey(t *testing.T) {
	cases := []struct {
		key   string
		index int
	}{
		{"pkgname", 0},
		{"pkgver", 1},
		{"arch", 2},
		{"pkgdesc", 3},
		{"url", 4},
		{"license", 5},
	}

	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			pkg := beforePackage()

			if !ApplyPackageField(pkg, tc.key, "after") {
				t.Fatalf("ApplyPackageField(%q) = false, want handled", tc.key)
			}

			fields := mappedFields(pkg)
			if fields[tc.index] != "after" {
				t.Errorf("field %d = %q after %q, want %q", tc.index, fields[tc.index], tc.key, "after")
			}
			for i, got := range fields {
				if i != tc.index && got != "before" {
					t.Errorf("field %d = %q after %q, want it unchanged at %q", i, got, tc.key, "before")
				}
			}
			if len(pkg.Metadata) != 0 {
				t.Errorf("metadata = %v after %q, want none", pkg.Metadata, tc.key)
			}
		})
	}
}

// TestApplyPackageFieldLeavesOtherKeysToTheCaller checks that a key the helper
// does not share, an empty key and a key of a different case report no
// handling and leave the package untouched, so the caller keeps them.
func TestApplyPackageFieldLeavesOtherKeysToTheCaller(t *testing.T) {
	for _, key := range []string{"", "depend", "conflict", "group", "packager", "builddate", "size", "unknown", "PkgName", "pkg_name"} {
		t.Run(key, func(t *testing.T) {
			pkg := beforePackage()

			if ApplyPackageField(pkg, key, "after") {
				t.Fatalf("ApplyPackageField(%q) = true, want the caller to handle it", key)
			}

			if got, want := mappedFields(pkg), mappedFields(beforePackage()); got != want {
				t.Errorf("fields = %v after %q, want them unchanged at %v", got, key, want)
			}
			if len(pkg.Metadata) != 0 {
				t.Errorf("metadata = %v after %q, want none", pkg.Metadata, key)
			}
		})
	}
}
