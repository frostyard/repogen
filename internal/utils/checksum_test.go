package utils

import (
	"testing"

	"github.com/frostyard/repogen/internal/models"
)

func TestSetPackageFile(t *testing.T) {
	checksum := Checksum{Size: 42, MD5: "md5", SHA1: "sha1", SHA256: "sha256", SHA512: "sha512"}
	pkg := models.Package{Name: "tool"}
	checksum.SetPackageFile(&pkg, "/input/tool.deb")

	if pkg.Filename != "/input/tool.deb" || pkg.Size != checksum.Size || pkg.Name != "tool" {
		t.Errorf("source or package name changed unexpectedly: %+v", pkg)
	}
	if pkg.MD5Sum != checksum.MD5 || pkg.SHA1Sum != checksum.SHA1 || pkg.SHA256Sum != checksum.SHA256 || pkg.SHA512Sum != checksum.SHA512 {
		t.Errorf("source digests = %q, %q, %q, %q, want %+v", pkg.MD5Sum, pkg.SHA1Sum, pkg.SHA256Sum, pkg.SHA512Sum, checksum)
	}
}
