package scanner

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// Magic bytes for package detection
var (
	// Debian packages start with "!<arch>\ndebian"
	debMagic = []byte("!<arch>\ndebian")

	// Gzip magic bytes (APK files are gzipped tars)
	gzipMagic = []byte{0x1F, 0x8B}

	// Zstandard magic bytes (Pacman packages .pkg.tar.zst)
	zstdMagic = []byte{0x28, 0xB5, 0x2F, 0xFD}

	// XZ magic bytes (Pacman packages .pkg.tar.xz)
	xzMagic = []byte{0xFD, 0x37, 0x7A, 0x58, 0x5A, 0x00}
)

// DetectPackageType determines the package type based on magic bytes and file extension
func DetectPackageType(path string) (PackageType, error) {
	// Open file
	f, err := os.Open(path)
	if err != nil {
		return TypeUnknown, err
	}
	defer func() { _ = f.Close() }()

	// Read first 512 bytes for magic byte detection
	header := make([]byte, 512)
	n, err := f.Read(header)
	if err != nil && n == 0 {
		return TypeUnknown, err
	}
	header = header[:n]

	ext := filepath.Ext(path)
	basename := filepath.Base(path)

	// Check for Debian package
	if bytes.HasPrefix(header, debMagic) || ext == ".deb" {
		return TypeDeb, nil
	}

	// Check for Alpine APK (gzipped tar with .apk extension)
	if bytes.HasPrefix(header, gzipMagic) && ext == ".apk" {
		return TypeApk, nil
	}

	// Check for Pacman package (.pkg.tar.zst, .pkg.tar.xz, .pkg.tar.gz, .pkg.tar)
	if strings.Contains(basename, ".pkg.tar.") {
		// Check compression format: zstd, xz, gzip (which needs the matching
		// suffix) or the trailing .pkg.tar branch, which the containment guard
		// above still gates: a bare x.pkg.tar never gets here, a compound name
		// such as a.pkg.tar.extra.pkg.tar does
		if bytes.HasPrefix(header, zstdMagic) || strings.HasSuffix(basename, ".pkg.tar.zst") ||
			bytes.HasPrefix(header, xzMagic) || strings.HasSuffix(basename, ".pkg.tar.xz") ||
			(bytes.HasPrefix(header, gzipMagic) && strings.HasSuffix(basename, ".pkg.tar.gz")) ||
			strings.HasSuffix(basename, ".pkg.tar") {
			return TypePacman, nil
		}
	}

	// Check for Homebrew bottle (filename pattern); every .bottle.tar.gz name
	// already contains .bottle.tar
	if strings.Contains(basename, ".bottle.tar") {
		return TypeHomebrewBottle, nil
	}

	// Check for systemd-sysext images (.raw, .raw.zst, .raw.xz, .raw.gz)
	if strings.HasSuffix(basename, ".raw") ||
		strings.HasSuffix(basename, ".raw.zst") ||
		strings.HasSuffix(basename, ".raw.xz") ||
		strings.HasSuffix(basename, ".raw.gz") {
		return TypeSysext, nil
	}

	return TypeUnknown, nil
}
