package apk

import (
	"strings"
	"testing"
)

// TestParsePKGINFOSharedFields pins the six .PKGINFO keys both APK and Pacman
// map onto the package struct, and the APK field each fills.
func TestParsePKGINFOSharedFields(t *testing.T) {
	pkg, err := parsePKGINFO([]byte(strings.Join([]string{
		"pkgname = tool",
		"pkgver = 1.0-r0",
		"arch = x86_64",
		"pkgdesc = A small tool",
		"url = https://example.com/tool",
		"license = MIT",
		"",
	}, "\n")))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, field := range []struct {
		name string
		got  string
		want string
	}{
		{"name", pkg.Name, "tool"},
		{"version", pkg.Version, "1.0-r0"},
		{"architecture", pkg.Architecture, "x86_64"},
		{"description", pkg.Description, "A small tool"},
		{"homepage", pkg.Homepage, "https://example.com/tool"},
		{"license", pkg.License, "MIT"},
	} {
		if field.got != field.want {
			t.Errorf("%s = %q, want %q", field.name, field.got, field.want)
		}
	}
	if len(pkg.Metadata) != 0 {
		t.Errorf("metadata = %v, want none for mapped fields", pkg.Metadata)
	}
}

// TestParsePKGINFOSeparatorAndWhitespace pins the strict " = " separator, the
// trimming of both sides, and the lines the parser passes over.
func TestParsePKGINFOSeparatorAndWhitespace(t *testing.T) {
	pkg, err := parsePKGINFO([]byte(strings.Join([]string{
		"   ",
		"junk without a separator",
		"pkgbuild=no-separator", // only the strict " = " separates a key from its value
		"  pkgname   =   tool  ",
		"",
	}, "\n")))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if pkg.Name != "tool" {
		t.Errorf("name = %q, want %q", pkg.Name, "tool")
	}
	if len(pkg.Metadata) != 0 {
		t.Errorf("metadata = %v, want no entry for a line without the strict separator", pkg.Metadata)
	}
}

// TestParsePKGINFOCommentLineIsMetadata pins that APK, unlike Pacman, has no
// comment rule: a line with the separator is a field whatever its key.
func TestParsePKGINFOCommentLineIsMetadata(t *testing.T) {
	pkg, err := parsePKGINFO([]byte("#compression = gzip\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := pkg.Metadata["#compression"]; got != "gzip" {
		t.Errorf("metadata[#compression] = %v, want %q", got, "gzip")
	}
}

// TestParsePKGINFORepeatedUnknownAndOrder pins the per-key behaviour: a scalar
// takes its last value, depend appends in order, and an unknown key keeps its
// text in metadata.
func TestParsePKGINFORepeatedUnknownAndOrder(t *testing.T) {
	pkg, err := parsePKGINFO([]byte(strings.Join([]string{
		"pkgname = first",
		"pkgname = second",
		"depend = b-first",
		"depend = a-second",
		"vendor = Example",
		"size = 2048",
		"size = not-a-number",
		"",
	}, "\n")))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if pkg.Name != "second" {
		t.Errorf("name = %q, want the last value %q", pkg.Name, "second")
	}
	if len(pkg.Dependencies) != 2 || pkg.Dependencies[0] != "b-first" || pkg.Dependencies[1] != "a-second" {
		t.Errorf("dependencies = %v, want [b-first a-second] in file order", pkg.Dependencies)
	}
	if got := pkg.Metadata["vendor"]; got != "Example" {
		t.Errorf("metadata[vendor] = %v, want %q", got, "Example")
	}
	// The first size parses and is kept; the unparsable one neither replaces it
	// nor lands in metadata under "size".
	if got := pkg.Metadata["installed_size"]; got != int64(2048) {
		t.Errorf("metadata[installed_size] = %v, want int64(2048)", got)
	}
	if _, ok := pkg.Metadata["size"]; ok {
		t.Errorf("metadata[size] = %v, want no entry for an unparsable size", pkg.Metadata["size"])
	}
}

// TestParsePKGINFOScannerErrorKeepsPartialPackage pins the APK error contract:
// a scan failure returns the fields read so far together with the error.
func TestParsePKGINFOScannerErrorKeepsPartialPackage(t *testing.T) {
	data := "pkgname = tool\npkgver = 1.0-r0\nlong = " + strings.Repeat("x", 70*1024) + "\n"

	pkg, err := parsePKGINFO([]byte(data))
	if err == nil {
		t.Fatal("error = nil, want the scanner's token-too-long error")
	}
	if pkg == nil {
		t.Fatal("package = nil, want the fields read before the failure")
	}
	if pkg.Name != "tool" || pkg.Version != "1.0-r0" {
		t.Errorf("package = (%q, %q), want the fields before the failing line", pkg.Name, pkg.Version)
	}
}
