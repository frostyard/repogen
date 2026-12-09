package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDetectPackageTypeIgnoresRPM pins ADR-0016: RPM generation was removed,
// so .rpm files and files with the RPM lead magic are not packages.
func TestDetectPackageTypeIgnoresRPM(t *testing.T) {
	dir := t.TempDir()
	rpmLead := []byte{0xED, 0xAB, 0xEE, 0xDB, 0x03, 0x00}

	for _, name := range []string{"pkg-1.0-1.x86_64.rpm", "renamed.bin"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, rpmLead, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := DetectPackageType(path)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if got != TypeUnknown {
			t.Errorf("%s: got %s, want unknown", name, got)
		}
	}

	scanned, err := NewFileSystemScanner().Scan(t.Context(), dir)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(scanned) != 0 {
		t.Errorf("scan found %d packages, want 0", len(scanned))
	}
}

// Byte prefixes used by the detection ladder. They are written out here rather
// than borrowed from the implementation so that a changed magic constant or
// comparison fails the characterization instead of moving with it.
var (
	charDebMagic  = []byte("!<arch>\ndebian")
	charGzipMagic = []byte{0x1F, 0x8B, 0x08, 0x00}
	charZstdMagic = []byte{0x28, 0xB5, 0x2F, 0xFD}
	charXZMagic   = []byte{0xFD, 0x37, 0x7A, 0x58, 0x5A, 0x00}
	charPlain     = []byte("not a package header")
)

// TestDetectPackageTypeLadder characterizes DetectPackageType: the check
// order (deb, apk, pacman, homebrew, sysext), the per-branch magic and
// filename predicates, and the inputs that fall through to TypeUnknown.
func TestDetectPackageTypeLadder(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		header   []byte
		want     PackageType
	}{
		// Debian: magic OR the .deb extension, before every later branch.
		{"deb magic, renamed file", "renamed.bin", charDebMagic, TypeDeb},
		{"deb extension, opaque content", "pkg_1.0_amd64.deb", charPlain, TypeDeb},
		{"deb extension beats pacman-shaped name", "pkg.pkg.tar.deb", charZstdMagic, TypeDeb},
		{"deb extension is case-sensitive", "pkg_1.0_amd64.DEB", charPlain, TypeUnknown},

		// APK: gzip magic AND the .apk extension, decided before pacman.
		{"apk gzip magic and extension", "tool-1.0.apk", charGzipMagic, TypeApk},
		{"apk extension without gzip magic", "tool-1.0.apk", charPlain, TypeUnknown},
		{"apk gzip magic without extension", "tool-1.0.apkgz", charGzipMagic, TypeUnknown},
		{"apk extension decides a gzip file with a pacman-shaped name", "tool.pkg.tar.apk", charGzipMagic, TypeApk},

		// Pacman: the name must contain ".pkg.tar." first; inside that guard
		// zstd/xz magic, the matching suffix, gzip magic plus the gzip
		// suffix, or a trailing ".pkg.tar" decides. The trailing suffix still
		// needs the guard: a bare x.pkg.tar never reaches it, while a compound
		// name such as a.pkg.tar.extra.pkg.tar does.
		{"pacman zstd magic and suffix", "pkg-1.0-1-x86_64.pkg.tar.zst", charZstdMagic, TypePacman},
		{"pacman zstd magic alone", "pkg-1.0-1-x86_64.pkg.tar.zzz", charZstdMagic, TypePacman},
		{"pacman zstd suffix alone", "pkg-1.0-1-x86_64.pkg.tar.zst", charPlain, TypePacman},
		{"pacman xz magic and suffix", "pkg-1.0-1-x86_64.pkg.tar.xz", charXZMagic, TypePacman},
		{"pacman xz magic alone", "pkg-1.0-1-x86_64.pkg.tar.xzdata", charXZMagic, TypePacman},
		{"pacman xz suffix alone", "pkg-1.0-1-x86_64.pkg.tar.xz", charPlain, TypePacman},
		{"pacman zstd magic wins over gzip suffix", "pkg-1.0-1-x86_64.pkg.tar.gz", charZstdMagic, TypePacman},
		{"pacman gzip magic and suffix", "pkg-1.0-1-x86_64.pkg.tar.gz", charGzipMagic, TypePacman},
		{"pacman gzip magic without gzip suffix", "pkg-1.0-1-x86_64.pkg.tar.bin", charGzipMagic, TypeUnknown},
		{"pacman gzip suffix without gzip magic", "pkg-1.0-1-x86_64.pkg.tar.gz", charPlain, TypeUnknown},
		{"pacman bare name fails the containment guard", "pkg-1.0-1-x86_64.pkg.tar", charGzipMagic, TypeUnknown},
		{"pacman bare name with zstd magic fails the containment guard", "pkg-1.0-1-x86_64.pkg.tar", charZstdMagic, TypeUnknown},
		{"pacman containment guard is case-sensitive", "x.PKG.TAR.zzz", charZstdMagic, TypeUnknown},
		{"pacman compound name reaches the trailing suffix branch", "a.pkg.tar.extra.pkg.tar", charPlain, TypePacman},
		{"pacman compound name with gzip magic", "a.pkg.tar.extra.pkg.tar.gz", charGzipMagic, TypePacman},
		{"pacman compound name with zstd suffix", "a.pkg.tar.extra.pkg.tar.zst", charPlain, TypePacman},
		{"pacman zstd suffix is case-sensitive", "a.pkg.tar.b.PKG.TAR.ZST", charPlain, TypeUnknown},
		{"pacman xz suffix is case-sensitive", "a.pkg.tar.b.PKG.TAR.XZ", charPlain, TypeUnknown},

		// Precedence over the later branches: the pacman suffix or magic wins
		// over a homebrew substring and a sysext suffix in the same name.
		{"pacman suffix wins over a homebrew substring", "x.bottle.tar.pkg.tar.zst", charPlain, TypePacman},
		{"pacman magic wins over a sysext suffix", "image.pkg.tar.x.raw", charZstdMagic, TypePacman},

		// Fall-through inside the pacman guard goes on to the later branches.
		{"pacman guard falls through to homebrew", "app.pkg.tar.bottle.tar.gz", charGzipMagic, TypeHomebrewBottle},
		{"pacman guard falls through to sysext", "image.pkg.tar.raw", charPlain, TypeSysext},

		// Homebrew: either bottle substring, content ignored.
		{"homebrew bottle tar gz substring", "tool-1.0-x86_64_linux.bottle.tar.gz", charPlain, TypeHomebrewBottle},
		{"homebrew bottle tar substring", "tool-1.0-x86_64_linux.bottle.tar", charPlain, TypeHomebrewBottle},
		{"homebrew substring anywhere in the name", "tool.bottle.tar.copy.bin", charPlain, TypeHomebrewBottle},
		{"homebrew wins over a sysext suffix", "tool.bottle.tar.raw", charPlain, TypeHomebrewBottle},
		{"homebrew substrings are case-sensitive", "tool.BOTTLE.TAR.gz", charPlain, TypeUnknown},
		{"homebrew needs the bottle marker", "tool-1.0-x86_64_linux.tar.gz", charGzipMagic, TypeUnknown},

		// Sysext: filename suffixes only, after pacman.
		{"sysext raw suffix", "image.raw", charPlain, TypeSysext},
		{"sysext raw zst suffix", "image.raw.zst", charPlain, TypeSysext},
		{"sysext raw xz suffix", "image.raw.xz", charPlain, TypeSysext},
		{"sysext raw gz suffix", "image.raw.gz", charPlain, TypeSysext},
		{"sysext suffix is case-sensitive", "image.RAW", charPlain, TypeUnknown},
		{"sysext needs a full suffix", "image.raw.qcow2", charPlain, TypeUnknown},

		// Nothing matches.
		{"plain file", "notes.txt", charPlain, TypeUnknown},
		{"gzip that is neither apk nor pacman", "archive.tar.gz", charGzipMagic, TypeUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tt.filename)
			if err := os.WriteFile(path, tt.header, 0o644); err != nil {
				t.Fatalf("write fixture: %v", err)
			}

			got, err := DetectPackageType(path)
			if err != nil {
				t.Fatalf("DetectPackageType(%q, %d header bytes) returned error: %v", tt.filename, len(tt.header), err)
			}
			if got != tt.want {
				t.Errorf("DetectPackageType(%q, %d header bytes) = %s, want %s",
					tt.filename, len(tt.header), got, tt.want)
			}
		})
	}
}

// TestDetectPackageTypeReadErrors keeps the detector's error contract: a
// missing file and an empty file both return TypeUnknown with an error.
func TestDetectPackageTypeReadErrors(t *testing.T) {
	dir := t.TempDir()

	empty := filepath.Join(dir, "empty.pkg.tar.zst")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	for _, path := range []string{
		filepath.Join(dir, "missing.pkg.tar.zst"),
		empty,
	} {
		got, err := DetectPackageType(path)
		if err == nil {
			t.Errorf("DetectPackageType(%q) = %s, want an error", filepath.Base(path), got)
			continue
		}
		if got != TypeUnknown {
			t.Errorf("DetectPackageType(%q) = %s with error %v, want unknown", filepath.Base(path), got, err)
		}
	}
}
