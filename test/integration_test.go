package test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestIntegration runs Docker-based integration tests for all repository types
func TestIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration tests in short mode")
	}

	// Check if Docker is available. The quick Make target requires it and
	// fails before the suite when it is missing or unusable; ordinary go test
	// keeps the historical skip.
	dockerErr := dockerAvailabilityError()
	if os.Getenv("REPOGEN_REQUIRE_DOCKER") == "1" {
		if dockerErr != nil {
			t.Fatalf("Docker is required for make test-integration-quick: %v", dockerErr)
		}
	} else if dockerErr != nil {
		t.Skipf("Docker not available, skipping integration tests: %v", dockerErr)
	}

	// Get project root
	projectRoot, err := getProjectRoot()
	if err != nil {
		t.Fatalf("Failed to find project root: %v", err)
	}

	// Build repogen binary
	t.Log("Building repogen binary...")
	if err := buildRepogen(projectRoot); err != nil {
		t.Fatalf("Failed to build repogen: %v", err)
	}

	// Setup test directory
	testDir := filepath.Join(projectRoot, "test", "integration-output")
	if err := os.RemoveAll(testDir); err != nil {
		t.Fatalf("Failed to clean test directory: %v", err)
	}
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Run tests for each repository type
	t.Run("Debian", func(t *testing.T) {
		testDebianRepository(t, projectRoot, testDir)
	})

	t.Run("DebianSigned", func(t *testing.T) {
		testDebianSignedRepository(t, projectRoot, testDir)
	})

	t.Run("DebianSignedTrixie", func(t *testing.T) {
		testDebianSignedTrixieRepository(t, projectRoot, testDir)
	})

	t.Run("DebianTrixie", func(t *testing.T) {
		testDebianTrixieRepository(t, projectRoot, testDir)
	})

	t.Run("Alpine", func(t *testing.T) {
		testAlpineRepository(t, projectRoot, testDir)
	})

	t.Run("Homebrew", func(t *testing.T) {
		testHomebrewRepository(t, projectRoot, testDir)
	})

	t.Run("Pacman", func(t *testing.T) {
		testPacmanRepository(t, projectRoot, testDir)
	})

	t.Run("ChecksumVerification", func(t *testing.T) {
		testChecksumVerification(t, projectRoot, testDir)
	})

	t.Run("IncrementalSkipDuplicates", func(t *testing.T) {
		testIncrementalSkipDuplicates(t, projectRoot, testDir)
	})
}

func testDebianRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "debian-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "debs")

	// Check if test packages exist
	if _, err := os.Stat(filepath.Join(fixturesDir, "repogen-test_1.0.0_amd64.deb")); os.IsNotExist(err) {
		t.Skip("Debian test packages not found, run build-test-packages.sh first")
	}

	// Generate repository
	t.Log("Generating Debian repository with 3 packages...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--codename", "testing",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Verify repository structure (3 packages)
	expectedFiles := []string{
		"dists/testing/Release",
		"dists/testing/main/binary-amd64/Packages",
		"dists/testing/main/binary-amd64/Packages.gz",
		"pool/main/r/repogen-test/repogen-test_1.0.0_amd64.deb",
		"pool/main/r/repogen-utils/repogen-utils_2.0.0_amd64.deb",
		"pool/main/r/repogen-gzipped/repogen-gzipped_3.0.0_amd64.deb",
	}
	for _, file := range expectedFiles {
		path := filepath.Join(repoDir, file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("Expected file not found: %s", file)
		}
	}

	// Verify InRelease exists (should always be generated now)
	inReleasePath := filepath.Join(repoDir, "dists", "testing", "InRelease")
	if _, err := os.Stat(inReleasePath); os.IsNotExist(err) {
		t.Errorf("InRelease file not found: %s", inReleasePath)
	}

	// Test repository in Docker
	t.Log("Testing repository in Debian container...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Run Debian container and test repository
	dockerCmd := exec.CommandContext(ctx, "docker", "run", "--rm",
		"-v", fmt.Sprintf("%s:/repo:ro", repoDir),
		"debian:bookworm",
		"bash", "-c", `
set -e
echo "deb [trusted=yes] file:///repo testing main" > /etc/apt/sources.list.d/test.list
apt-get update
apt-cache policy repogen-test repogen-utils repogen-gzipped
apt-get install -y repogen-test repogen-utils repogen-gzipped
repogen-test
repogen-utils
repogen-gzipped
`,
	)
	dockerCmd.Stdout = os.Stdout
	dockerCmd.Stderr = os.Stderr

	if err := dockerCmd.Run(); err != nil {
		t.Fatalf("Docker test failed: %v", err)
	}

	t.Log("✓ Debian repository test passed")
}

func testDebianSignedRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "debian-signed-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "debs")
	gpgFixturesDir := filepath.Join(projectRoot, "test", "fixtures", "gpg-keys")

	// Check if test packages exist
	if _, err := os.Stat(filepath.Join(fixturesDir, "repogen-test_1.0.0_amd64.deb")); os.IsNotExist(err) {
		t.Skip("Debian test packages not found, run build-test-packages.sh first")
	}

	// Use fixture keys
	keyPath := filepath.Join(gpgFixturesDir, "test-key.asc")
	pubKeyPath := filepath.Join(gpgFixturesDir, "test-key-pub.asc")

	// Check if test keys exist
	if _, err := os.Stat(keyPath); os.IsNotExist(err) {
		t.Fatalf("Test GPG keys not found at %s", keyPath)
	}

	// Generate signed repository
	t.Log("Generating signed Debian repository...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--codename", "testing",
		"--gpg-key", keyPath,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate signed repository: %v\nOutput: %s", err, output)
	}

	// Verify InRelease is signed (contains PGP signature)
	inReleasePath := filepath.Join(repoDir, "dists", "testing", "InRelease")
	inReleaseData, err := os.ReadFile(inReleasePath)
	if err != nil {
		t.Fatalf("Failed to read InRelease: %v", err)
	}

	inReleaseContent := string(inReleaseData)
	if !strings.Contains(inReleaseContent, "-----BEGIN PGP SIGNED MESSAGE-----") {
		t.Errorf("InRelease missing PGP signed message header")
	}
	if !strings.Contains(inReleaseContent, "-----BEGIN PGP SIGNATURE-----") {
		t.Errorf("InRelease missing PGP signature block")
	}
	if !strings.Contains(inReleaseContent, "Hash: SHA512") {
		t.Errorf("InRelease missing Hash header")
	}

	// Verify Release.gpg exists
	releaseGpgPath := filepath.Join(repoDir, "dists", "testing", "Release.gpg")
	if _, err := os.Stat(releaseGpgPath); os.IsNotExist(err) {
		t.Errorf("Release.gpg not found for signed repository")
	}

	// Test repository in Docker with GPG verification (no trusted=yes!)
	t.Log("Testing signed repository in Debian container WITH signature verification...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Read public key for Docker
	pubKeyData, err := os.ReadFile(pubKeyPath)
	if err != nil {
		t.Fatalf("Failed to read public key: %v", err)
	}

	dockerCmd := exec.CommandContext(ctx, "docker", "run", "--rm",
		"-v", fmt.Sprintf("%s:/repo:ro", repoDir),
		"debian:bookworm",
		"bash", "-c", fmt.Sprintf(`
set -e

# Install GPG
apt-get update -qq
apt-get install -y -qq gnupg > /dev/null

# Import GPG public key
cat > /tmp/repo-key.asc <<'PUBKEY_EOF'
%s
PUBKEY_EOF
gpg --dearmor < /tmp/repo-key.asc > /etc/apt/trusted.gpg.d/repogen-test.gpg

# Add repository WITHOUT trusted=yes (signature will be verified!)
echo "deb file:///repo testing main" > /etc/apt/sources.list.d/test.list

# This should succeed with proper signature validation
apt-get update

# Verify packages are available
apt-cache policy repogen-test repogen-utils repogen-gzipped

# Install packages
apt-get install -y repogen-test repogen-utils repogen-gzipped

# Verify installed
repogen-test
repogen-utils
repogen-gzipped
`, string(pubKeyData)),
	)
	dockerCmd.Stdout = os.Stdout
	dockerCmd.Stderr = os.Stderr

	if err := dockerCmd.Run(); err != nil {
		t.Fatalf("Docker signed repository test failed: %v", err)
	}

	t.Log("✓ Signed Debian repository test passed (signature verified by APT)")
}

func testDebianSignedTrixieRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "debian-signed-trixie-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "debs")
	gpgFixturesDir := filepath.Join(projectRoot, "test", "fixtures", "gpg-keys")

	// Check if test packages exist
	if _, err := os.Stat(filepath.Join(fixturesDir, "repogen-test_1.0.0_amd64.deb")); os.IsNotExist(err) {
		t.Skip("Debian test packages not found, run build-test-packages.sh first")
	}

	// Use fixture keys
	keyPath := filepath.Join(gpgFixturesDir, "test-key.asc")
	pubKeyPath := filepath.Join(gpgFixturesDir, "test-key-pub.asc")

	// Check if test keys exist
	if _, err := os.Stat(keyPath); os.IsNotExist(err) {
		t.Fatalf("Test GPG keys not found at %s", keyPath)
	}

	// Generate signed repository
	t.Log("Generating signed Debian repository for Trixie...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--codename", "testing",
		"--gpg-key", keyPath,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate signed repository: %v\nOutput: %s", err, output)
	}

	// Verify InRelease is signed (contains PGP signature)
	inReleasePath := filepath.Join(repoDir, "dists", "testing", "InRelease")
	inReleaseData, err := os.ReadFile(inReleasePath)
	if err != nil {
		t.Fatalf("Failed to read InRelease: %v", err)
	}

	inReleaseContent := string(inReleaseData)
	if !strings.Contains(inReleaseContent, "-----BEGIN PGP SIGNED MESSAGE-----") {
		t.Errorf("InRelease missing PGP signed message header")
	}
	if !strings.Contains(inReleaseContent, "-----BEGIN PGP SIGNATURE-----") {
		t.Errorf("InRelease missing PGP signature block")
	}
	if !strings.Contains(inReleaseContent, "Hash: SHA512") {
		t.Errorf("InRelease missing Hash header")
	}

	// Test repository in Debian Trixie with GPG verification (no trusted=yes!)
	t.Log("Testing signed repository in Debian Trixie container WITH signature verification...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Read public key for Docker
	pubKeyData, err := os.ReadFile(pubKeyPath)
	if err != nil {
		t.Fatalf("Failed to read public key: %v", err)
	}

	dockerCmd := exec.CommandContext(ctx, "docker", "run", "--rm",
		"-v", fmt.Sprintf("%s:/repo:ro", repoDir),
		"debian:trixie",
		"bash", "-c", fmt.Sprintf(`
set -e

# Install GPG
apt-get update -qq
apt-get install -y -qq gnupg > /dev/null

# Import GPG public key
cat > /tmp/repo-key.asc <<'PUBKEY_EOF'
%s
PUBKEY_EOF
gpg --dearmor < /tmp/repo-key.asc > /etc/apt/trusted.gpg.d/repogen-test.gpg

# Add repository WITHOUT trusted=yes (signature will be verified!)
echo "deb file:///repo testing main" > /etc/apt/sources.list.d/test.list

# This should succeed with proper signature validation
apt-get update

# Verify packages are available
apt-cache policy repogen-test repogen-utils repogen-gzipped

# Install packages
apt-get install -y repogen-test repogen-utils repogen-gzipped

# Verify installed
repogen-test
repogen-utils
repogen-gzipped
`, string(pubKeyData)),
	)
	dockerCmd.Stdout = os.Stdout
	dockerCmd.Stderr = os.Stderr

	if err := dockerCmd.Run(); err != nil {
		t.Fatalf("Docker Trixie signed repository test failed: %v", err)
	}

	t.Log("✓ Signed Debian Trixie repository test passed (signature verified by APT)")
}

func testDebianTrixieRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "debian-trixie-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "debs")

	// Check if test packages exist
	if _, err := os.Stat(filepath.Join(fixturesDir, "repogen-test_1.0.0_amd64.deb")); os.IsNotExist(err) {
		t.Skip("Debian test packages not found, run build-test-packages.sh first")
	}

	// Generate unsigned repository (no GPG flags)
	t.Log("Generating unsigned Debian repository for Trixie testing...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--codename", "testing",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Verify InRelease exists for unsigned repository
	inReleasePath := filepath.Join(repoDir, "dists", "testing", "InRelease")
	if _, err := os.Stat(inReleasePath); os.IsNotExist(err) {
		t.Errorf("InRelease file not found for unsigned repository: %s", inReleasePath)
	}

	// Verify Release exists (backward compatibility)
	releasePath := filepath.Join(repoDir, "dists", "testing", "Release")
	if _, err := os.Stat(releasePath); os.IsNotExist(err) {
		t.Errorf("Release file not found: %s", releasePath)
	}

	// Verify Release.gpg does NOT exist (unsigned repo)
	releaseGpgPath := filepath.Join(repoDir, "dists", "testing", "Release.gpg")
	if _, err := os.Stat(releaseGpgPath); !os.IsNotExist(err) {
		t.Errorf("Release.gpg should not exist for unsigned repository")
	}

	// Verify InRelease content matches Release content (unsigned)
	inReleaseData, err := os.ReadFile(inReleasePath)
	if err != nil {
		t.Fatalf("Failed to read InRelease: %v", err)
	}
	releaseData, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatalf("Failed to read Release: %v", err)
	}
	if !bytes.Equal(inReleaseData, releaseData) {
		t.Errorf("InRelease content should match Release content for unsigned repository")
	}

	// Test repository in Debian Trixie container
	t.Log("Testing repository in Debian Trixie container...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dockerCmd := exec.CommandContext(ctx, "docker", "run", "--rm",
		"-v", fmt.Sprintf("%s:/repo:ro", repoDir),
		"debian:trixie",
		"bash", "-c", `
set -e
echo "deb [trusted=yes] file:///repo testing main" > /etc/apt/sources.list.d/test.list
apt-get update
apt-cache policy repogen-test repogen-utils repogen-gzipped
apt-get install -y repogen-test repogen-utils repogen-gzipped
repogen-test
repogen-utils
repogen-gzipped
`,
	)
	dockerCmd.Stdout = os.Stdout
	dockerCmd.Stderr = os.Stderr

	if err := dockerCmd.Run(); err != nil {
		t.Fatalf("Docker Trixie test failed: %v", err)
	}

	t.Log("✓ Debian Trixie repository test passed")
}

func testAlpineRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "alpine-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "apks")

	// Check if test packages exist
	apks, _ := filepath.Glob(filepath.Join(fixturesDir, "*.apk"))
	if len(apks) < 2 {
		t.Skip("Alpine test packages not found (need 2), run build-test-packages.sh first")
	}

	// Generate repository
	t.Log("Generating Alpine repository with 2 packages...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--arch", "x86_64",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Verify repository structure (2 packages)
	expectedFiles := []string{
		"x86_64/APKINDEX.tar.gz",
		"x86_64/repogen-test-1.0.0-r0.apk",
		"x86_64/repogen-utils-2.0.0-r0.apk",
	}
	for _, file := range expectedFiles {
		path := filepath.Join(repoDir, file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("Expected file not found: %s", file)
		}
	}

	// Test repository structure (actual package installation requires signing)
	t.Log("Verifying APKINDEX structure...")
	apkindexPath := filepath.Join(repoDir, "x86_64", "APKINDEX.tar.gz")
	if _, err := os.Stat(apkindexPath); err != nil {
		t.Fatalf("APKINDEX.tar.gz not found: %v", err)
	}

	// Extract and verify APKINDEX content
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancel()

	tarCmd := exec.CommandContext(ctx, "tar", "-xzf", apkindexPath, "-O", "APKINDEX")
	output, err := tarCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Failed to extract APKINDEX: %v\nOutput: %s", err, output)
	}

	// Verify APKINDEX contains both packages
	content := string(output)
	if !strings.Contains(content, "P:repogen-test") {
		t.Fatalf("APKINDEX does not contain first package name")
	}
	if !strings.Contains(content, "V:1.0.0-r0") {
		t.Fatalf("APKINDEX does not contain first package version")
	}
	if !strings.Contains(content, "P:repogen-utils") {
		t.Fatalf("APKINDEX does not contain second package name")
	}
	if !strings.Contains(content, "V:2.0.0-r0") {
		t.Fatalf("APKINDEX does not contain second package version")
	}
	if !strings.Contains(content, "A:x86_64") {
		t.Fatalf("APKINDEX does not contain architecture")
	}

	t.Log("✓ Alpine repository test passed (structure verification)")
	t.Log("Note: Full package installation requires GPG/RSA signing")
}

func testHomebrewRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "homebrew-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "bottles")

	// Check if test bottles exist
	bottles, _ := filepath.Glob(filepath.Join(fixturesDir, "*.bottle.tar.gz"))
	if len(bottles) < 2 {
		t.Skip("Homebrew test bottles not found (need 2), run build-test-packages.sh first")
	}

	// Generate repository
	t.Log("Generating Homebrew repository with 2 packages...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--base-url", "file:///repo",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Verify repository structure (2 packages)
	expectedFiles := []string{
		"Formula/repogen-test.rb",
		"Formula/repogen-utils.rb",
		"bottles/repogen-test--1.0.0.x86_64_linux.bottle.tar.gz",
		"bottles/repogen-utils--2.0.0.x86_64_linux.bottle.tar.gz",
	}
	for _, file := range expectedFiles {
		path := filepath.Join(repoDir, file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("Expected file not found: %s", file)
		}
	}

	// Verify both formula files are valid Ruby and carry the version that the
	// bottle filename encodes
	formulas := map[string][]string{
		"repogen-test":  {"class RepogenTest < Formula", "desc", `version "1.0.0"`},
		"repogen-utils": {"class RepogenUtils < Formula", "desc", `version "2.0.0"`},
	}

	for name, requiredStrings := range formulas {
		formulaPath := filepath.Join(repoDir, "Formula", name+".rb")
		formulaData, err := os.ReadFile(formulaPath)
		if err != nil {
			t.Fatalf("Failed to read formula %s: %v", name, err)
		}

		formulaContent := string(formulaData)
		for _, required := range requiredStrings {
			if !contains(formulaContent, required) {
				t.Errorf("Formula %s missing required content: %s", name, required)
			}
		}
	}

	t.Log("✓ Homebrew repository test passed")
}

func testPacmanRepository(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "pacman-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "pacman")

	// Check if test packages exist
	pkgs, _ := filepath.Glob(filepath.Join(fixturesDir, "*.pkg.tar.*"))
	if len(pkgs) == 0 {
		t.Skip("Pacman test packages not found, run build-test-packages.sh first")
	}

	// Generate repository
	t.Logf("Generating Pacman repository with %d packages...", len(pkgs))
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--repo-name", "test-repo",
		"--arch", "x86_64",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Verify repository structure
	expectedFiles := []string{
		"x86_64/test-repo.db.tar.zst",
		"x86_64/test-repo.db",
	}
	for _, file := range expectedFiles {
		path := filepath.Join(repoDir, file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("Expected file not found: %s", file)
		}
	}

	// Verify .db file has content (not a symlink, but a copy)
	dbPath := filepath.Join(repoDir, "x86_64", "test-repo.db")
	dbInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Errorf("Failed to stat .db file: %v", err)
	} else if dbInfo.Size() == 0 {
		t.Error(".db file is empty")
	}

	// Verify packages were copied
	copiedPkgs, _ := filepath.Glob(filepath.Join(repoDir, "x86_64", "*.pkg.tar.*"))
	if len(copiedPkgs) == 0 {
		t.Error("No packages found in generated repository")
	}

	// Verify database structure
	t.Log("Verifying database structure...")
	dbTarPath := filepath.Join(repoDir, "x86_64", "test-repo.db.tar.zst")

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancel()

	// List database contents
	zstdCmd := exec.CommandContext(ctx, "zstd", "-d", "-c", dbTarPath)
	tarCmd := exec.CommandContext(ctx, "tar", "-t")

	zstdOut, err := zstdCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("Failed to create pipe: %v", err)
	}
	tarCmd.Stdin = zstdOut

	// Start zstd command first
	if err := zstdCmd.Start(); err != nil {
		t.Fatalf("Failed to start zstd command: %v", err)
	}

	// Get tar output
	output, err := tarCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Failed to list database contents: %v\nOutput: %s", err, output)
	}

	// Wait for zstd to finish
	if err := zstdCmd.Wait(); err != nil {
		t.Fatalf("zstd command failed: %v", err)
	}

	content := string(output)
	t.Logf("Database contents:\n%s", content)

	// Verify database contains desc files
	if !strings.Contains(content, "/desc") {
		t.Error("Database missing desc files")
	}

	// Test repository in Docker (Arch Linux container)
	t.Log("Testing repository in Arch Linux container...")
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dockerCmd := exec.CommandContext(ctx, "docker", "run", "--rm",
		"-v", fmt.Sprintf("%s:/repo:ro", repoDir),
		"archlinux:latest",
		"bash", "-c", `
set -e

# Update package databases
pacman -Sy --noconfirm

# Add local repository (trusted, no signature verification)
cat >> /etc/pacman.conf <<EOF

[test-repo]
SigLevel = Optional TrustAll
Server = file:///repo/\$arch
EOF

# Update databases with new repo
pacman -Sy

# List available packages from test repo
echo "Available packages in test-repo:"
pacman -Sl test-repo

# Install package from test repo
echo "Installing nano from test-repo..."
pacman -S --noconfirm test-repo/nano

# Verify installation
echo "Verifying nano installation..."
nano --version
command -v nano

echo "✓ Package installed and verified successfully!"
`,
	)
	dockerCmd.Stdout = os.Stdout
	dockerCmd.Stderr = os.Stderr

	if err := dockerCmd.Run(); err != nil {
		t.Fatalf("Docker test failed: %v", err)
	}

	t.Log("✓ Pacman repository test passed")
}

func testChecksumVerification(t *testing.T, projectRoot, testDir string) {
	// Test checksum verification for different package types
	t.Run("Pacman", func(t *testing.T) {
		verifyPacmanChecksums(t, projectRoot, testDir)
	})

	t.Run("Debian", func(t *testing.T) {
		verifyDebianChecksums(t, projectRoot, testDir)
	})

	t.Run("APK", func(t *testing.T) {
		verifyAPKChecksums(t, projectRoot, testDir)
	})
}

func verifyPacmanChecksums(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "checksum-pacman-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "pacman")

	// Check if test packages exist
	pkgs, _ := filepath.Glob(filepath.Join(fixturesDir, "*.pkg.tar.*"))
	if len(pkgs) == 0 {
		t.Skip("Pacman test packages not found")
	}

	// Generate repository
	t.Log("Generating Pacman repository for checksum verification...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--repo-name", "test-repo",
		"--arch", "x86_64",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Extract and parse database
	dbPath := filepath.Join(repoDir, "x86_64", "test-repo.db.tar.zst")
	checksums, err := extractPacmanChecksums(dbPath)
	if err != nil {
		t.Fatalf("Failed to extract checksums from database: %v", err)
	}

	// Verify checksums match actual files
	for filename, expectedMD5 := range checksums {
		pkgPath := filepath.Join(repoDir, "x86_64", filename)
		actualMD5, err := calculateMD5(pkgPath)
		if err != nil {
			t.Errorf("Failed to calculate checksum for %s: %v", filename, err)
			continue
		}

		if actualMD5 != expectedMD5 {
			t.Errorf("Checksum mismatch for %s:\n  Expected (from DB): %s\n  Actual (from file): %s",
				filename, expectedMD5, actualMD5)
		} else {
			t.Logf("✓ Checksum verified for %s", filename)
		}
	}
}

func verifyDebianChecksums(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "checksum-deb-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "debs")

	// Check if test packages exist
	if _, err := os.Stat(filepath.Join(fixturesDir, "repogen-test_1.0.0_amd64.deb")); os.IsNotExist(err) {
		t.Skip("Debian test packages not found")
	}

	// Generate repository
	t.Log("Generating Debian repository for checksum verification...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--codename", "testing",
		"--origin", "testing",
		"--arch", "amd64",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Parse Packages file
	packagesPath := filepath.Join(repoDir, "dists", "testing", "main", "binary-amd64", "Packages")
	checksums, err := extractDebianChecksums(packagesPath)
	if err != nil {
		t.Fatalf("Failed to extract checksums from Packages file: %v", err)
	}

	// Verify checksums match actual files
	for relPath, expectedMD5 := range checksums {
		pkgPath := filepath.Join(repoDir, relPath)
		actualMD5, err := calculateMD5(pkgPath)
		if err != nil {
			t.Errorf("Failed to calculate checksum for %s: %v", relPath, err)
			continue
		}

		if actualMD5 != expectedMD5 {
			t.Errorf("Checksum mismatch for %s:\n  Expected (from Packages): %s\n  Actual (from file): %s",
				relPath, expectedMD5, actualMD5)
		} else {
			t.Logf("✓ Checksum verified for %s", relPath)
		}
	}
}

func verifyAPKChecksums(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "checksum-apk-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "apks")

	// Check if test packages exist
	apks, _ := filepath.Glob(filepath.Join(fixturesDir, "*.apk"))
	if len(apks) == 0 {
		t.Skip("APK test packages not found")
	}

	// Generate repository
	t.Log("Generating APK repository for checksum verification...")
	repoGenBin := filepath.Join(projectRoot, "repogen")
	cmd := exec.Command(repoGenBin, "generate",
		"--input-dir", fixturesDir,
		"--output-dir", repoDir,
		"--arch", "x86_64",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate repository: %v\nOutput: %s", err, output)
	}

	// Parse APKINDEX
	apkindexPath := filepath.Join(repoDir, "x86_64", "APKINDEX.tar.gz")
	checksums, err := extractAPKChecksums(apkindexPath)
	if err != nil {
		t.Fatalf("Failed to extract checksums from APKINDEX: %v", err)
	}

	// Verify checksums match actual files
	for filename, expectedSHA1 := range checksums {
		pkgPath := filepath.Join(repoDir, "x86_64", filename)
		actualSHA1, err := calculateSHA1(pkgPath)
		if err != nil {
			t.Errorf("Failed to calculate checksum for %s: %v", filename, err)
			continue
		}

		if actualSHA1 != expectedSHA1 {
			t.Errorf("Checksum mismatch for %s:\n  Expected (from APKINDEX): %s\n  Actual (from file): %s",
				filename, expectedSHA1, actualSHA1)
		} else {
			t.Logf("✓ Checksum verified for %s", filename)
		}
	}
}

// Helper functions

// dockerAvailabilityError probes a usable Docker CLI and daemon. It is
// bounded so a hung daemon cannot hold the quick target, and it distinguishes
// a missing CLI, a CLI whose daemon is not usable, a daemon that misses the
// deadline, and a probe whose output pipe is held open by a child process.
func dockerAvailabilityError() error {
	dockerPath, err := exec.LookPath("docker")
	if err != nil {
		return fmt.Errorf("docker CLI not found in PATH: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, dockerPath, "version")
	// A wrapper can exit while a child it started keeps stdout/stderr open. Bound
	// the wait for those pipes so the probe cannot outlive the deadline by much.
	cmd.WaitDelay = 2 * time.Second
	output, err := cmd.CombinedOutput()
	if err != nil {
		switch {
		case errors.Is(err, exec.ErrWaitDelay):
			return fmt.Errorf("docker version exited but left its output open (a child process still holds stdout/stderr)")
		case ctx.Err() == context.DeadlineExceeded:
			return fmt.Errorf("docker daemon did not answer `docker version` within 10s")
		default:
			return fmt.Errorf("docker daemon is not usable (`docker version` failed): %w: %s", err, strings.TrimSpace(string(output)))
		}
	}
	return nil
}

func getProjectRoot() (string, error) {
	// Try to find go.mod
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return "", fmt.Errorf("could not find project root (go.mod)")
}

func buildRepogen(projectRoot string) error {
	cmd := exec.Command("go", "build", "-o", "repogen", "./cmd/repogen")
	cmd.Dir = projectRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) &&
		(s[:len(substr)] == substr || s[len(s)-len(substr):] == substr ||
			len(s) > len(substr)+1 && findInString(s, substr)))
}

func findInString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Checksum extraction and calculation helpers

func extractPacmanChecksums(dbPath string) (map[string]string, error) {
	checksums := make(map[string]string)

	// Decompress and extract database
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	zstdCmd := exec.CommandContext(ctx, "zstd", "-d", "-c", dbPath)
	tarCmd := exec.CommandContext(ctx, "tar", "-x", "-C", os.TempDir())

	zstdOut, err := zstdCmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	tarCmd.Stdin = zstdOut

	if err := zstdCmd.Start(); err != nil {
		return nil, err
	}

	output, err := tarCmd.CombinedOutput()
	if err != nil {
		_ = zstdCmd.Wait()
		return nil, fmt.Errorf("tar extraction failed: %v\nOutput: %s", err, output)
	}

	if err := zstdCmd.Wait(); err != nil {
		return nil, err
	}

	// Find and parse desc files
	descFiles, _ := filepath.Glob(filepath.Join(os.TempDir(), "*/desc"))
	for _, descFile := range descFiles {
		content, err := os.ReadFile(descFile)
		if err != nil {
			continue
		}

		var filename, md5sum string
		lines := strings.Split(string(content), "\n")
		for i := 0; i < len(lines); i++ {
			if lines[i] == "%FILENAME%" && i+1 < len(lines) {
				filename = lines[i+1]
			}
			if lines[i] == "%MD5SUM%" && i+1 < len(lines) {
				md5sum = lines[i+1]
			}
		}

		if filename != "" && md5sum != "" {
			checksums[filename] = md5sum
		}

		// Clean up
		_ = os.RemoveAll(filepath.Dir(descFile))
	}

	return checksums, nil
}

func extractDebianChecksums(packagesPath string) (map[string]string, error) {
	checksums := make(map[string]string)

	content, err := os.ReadFile(packagesPath)
	if err != nil {
		return nil, err
	}

	var currentFilename string
	lines := strings.Split(string(content), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "Filename: ") {
			currentFilename = strings.TrimPrefix(line, "Filename: ")
		}
		if strings.HasPrefix(line, "MD5sum: ") && currentFilename != "" {
			md5sum := strings.TrimPrefix(line, "MD5sum: ")
			checksums[currentFilename] = md5sum
			currentFilename = ""
		}
	}

	return checksums, nil
}

func extractAPKChecksums(apkindexPath string) (map[string]string, error) {
	checksums := make(map[string]string)

	// Extract APKINDEX from tar.gz
	cmd := exec.Command("tar", "-xzOf", apkindexPath, "APKINDEX")
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	content := string(output)
	var currentFilename, currentChecksum string
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "P:") {
			// Reset for new package
			if currentFilename != "" && currentChecksum != "" {
				checksums[currentFilename] = currentChecksum
			}
			currentFilename = ""
			currentChecksum = ""
		}
		// C field contains SHA1 checksum (without Q prefix)
		if strings.HasPrefix(line, "C:") {
			currentChecksum = strings.TrimPrefix(line, "C:")
		}
		// P field starts a new package entry
		// We use a simpler glob-based approach below for matching
		_ = currentFilename // mark as used for linter
	}

	// For simplicity, just glob the directory and match checksums
	// APK naming is complex, so we'll match by finding all .apk files
	dir := filepath.Dir(apkindexPath)
	apkFiles, _ := filepath.Glob(filepath.Join(dir, "*.apk"))
	for _, apkFile := range apkFiles {
		filename := filepath.Base(apkFile)
		// Find matching checksum from APKINDEX by filename pattern
		if len(filename) > 20 && strings.Contains(content, filename[:20]) { // Match first part of filename
			// Find the C: line near this match
			idx := strings.Index(content, filename[:20])
			if idx >= 0 {
				beforeMatch := content[:idx]
				lastC := strings.LastIndex(beforeMatch, "\nC:")
				if lastC >= 0 {
					endC := strings.Index(content[lastC+3:], "\n")
					if endC > 0 {
						checksums[filename] = content[lastC+3 : lastC+3+endC]
					}
				}
			}
		}
	}

	return checksums, nil
}

func calculateMD5(path string) (string, error) {
	cmd := exec.Command("md5sum", path)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}

	parts := strings.Fields(string(output))
	if len(parts) == 0 {
		return "", fmt.Errorf("invalid md5sum output")
	}

	return parts[0], nil
}

func calculateSHA1(path string) (string, error) {
	cmd := exec.Command("sha1sum", path)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}

	parts := strings.Fields(string(output))
	if len(parts) == 0 {
		return "", fmt.Errorf("invalid sha1sum output")
	}

	return parts[0], nil
}

// testIncrementalSkipDuplicates tests the --skip-duplicates flag behavior
func testIncrementalSkipDuplicates(t *testing.T, projectRoot, testDir string) {
	repoDir := filepath.Join(testDir, "incremental-skip-duplicates-repo")
	fixturesDir := filepath.Join(projectRoot, "test", "fixtures", "apks")
	repoGenBin := filepath.Join(projectRoot, "repogen")

	// Check if test packages exist
	if _, err := os.Stat(filepath.Join(fixturesDir, "repogen-test-1.0.0-r0.apk")); os.IsNotExist(err) {
		t.Skip("APK test packages not found, run build-test-packages.sh first")
	}

	// Clean up repo directory
	if err := os.RemoveAll(repoDir); err != nil {
		t.Fatalf("Failed to clean repo directory: %v", err)
	}

	// Step 1: Initial repository generation with first package
	t.Log("Step 1: Creating initial repository with repogen-test package...")
	initialInputDir := filepath.Join(testDir, "skip-dup-input-1")
	if err := os.MkdirAll(initialInputDir, 0755); err != nil {
		t.Fatalf("Failed to create initial input directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(initialInputDir) })

	// Copy first package to input directory
	if err := copyFile(
		filepath.Join(fixturesDir, "repogen-test-1.0.0-r0.apk"),
		filepath.Join(initialInputDir, "repogen-test-1.0.0-r0.apk"),
	); err != nil {
		t.Fatalf("Failed to copy first package: %v", err)
	}

	cmd := exec.Command(repoGenBin, "generate",
		"--arch", "x86_64",
		"--input-dir", initialInputDir,
		"--output-dir", repoDir,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate initial repository: %v\nOutput: %s", err, output)
	}

	// Verify initial repository has 1 package
	verifyAPKPackageCount(t, repoDir, 1)

	// Step 2: Run incremental with duplicate - should fail WITHOUT --skip-duplicates
	t.Log("Step 2: Testing incremental mode fails on duplicate without --skip-duplicates...")
	cmd = exec.Command(repoGenBin, "generate",
		"--arch", "x86_64",
		"--input-dir", initialInputDir,
		"--output-dir", repoDir,
		"--incremental",
	)
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("Expected incremental mode to fail on duplicate, but it succeeded\nOutput: %s", output)
	}
	if !strings.Contains(string(output), "already exist in repository") {
		t.Fatalf("Expected duplicate error message, got: %s", output)
	}
	t.Log("  ✓ Correctly failed on duplicate without --skip-duplicates")

	// Step 3: Run incremental with duplicate and --skip-duplicates - should succeed
	t.Log("Step 3: Testing incremental mode with --skip-duplicates skips duplicate...")
	cmd = exec.Command(repoGenBin, "generate",
		"--arch", "x86_64",
		"--input-dir", initialInputDir,
		"--output-dir", repoDir,
		"--incremental",
		"--skip-duplicates",
	)
	output, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Expected incremental mode with --skip-duplicates to succeed: %v\nOutput: %s", err, output)
	}
	if !strings.Contains(string(output), "Skipping") {
		t.Logf("Warning: Expected 'Skipping' in output, got: %s", output)
	}
	t.Log("  ✓ Correctly skipped duplicate with --skip-duplicates")

	// Verify repository still has 1 package (no duplicates added)
	verifyAPKPackageCount(t, repoDir, 1)

	// Step 4: Run incremental with new package and duplicate, --skip-duplicates should add new only
	t.Log("Step 4: Testing incremental with mix of duplicate and new package...")
	mixedInputDir := filepath.Join(testDir, "skip-dup-input-2")
	if err := os.MkdirAll(mixedInputDir, 0755); err != nil {
		t.Fatalf("Failed to create mixed input directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(mixedInputDir) })

	// Copy both packages (one duplicate, one new)
	if err := copyFile(
		filepath.Join(fixturesDir, "repogen-test-1.0.0-r0.apk"),
		filepath.Join(mixedInputDir, "repogen-test-1.0.0-r0.apk"),
	); err != nil {
		t.Fatalf("Failed to copy duplicate package: %v", err)
	}
	if err := copyFile(
		filepath.Join(fixturesDir, "repogen-utils-2.0.0-r0.apk"),
		filepath.Join(mixedInputDir, "repogen-utils-2.0.0-r0.apk"),
	); err != nil {
		t.Fatalf("Failed to copy new package: %v", err)
	}

	cmd = exec.Command(repoGenBin, "generate",
		"--arch", "x86_64",
		"--input-dir", mixedInputDir,
		"--output-dir", repoDir,
		"--incremental",
		"--skip-duplicates",
	)
	output, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Expected incremental with --skip-duplicates to succeed: %v\nOutput: %s", err, output)
	}
	t.Logf("Output: %s", output)
	t.Log("  ✓ Correctly processed mix of duplicate and new package")

	// Verify repository now has 2 packages (original + new, not the duplicate)
	verifyAPKPackageCount(t, repoDir, 2)

	// Step 5: Verify --skip-duplicates has no effect without --incremental
	t.Log("Step 5: Testing --skip-duplicates without --incremental (non-incremental mode)...")
	nonIncrementalDir := filepath.Join(testDir, "skip-dup-non-incremental-repo")
	if err := os.RemoveAll(nonIncrementalDir); err != nil {
		t.Fatalf("Failed to clean non-incremental repo directory: %v", err)
	}

	cmd = exec.Command(repoGenBin, "generate",
		"--arch", "x86_64",
		"--input-dir", initialInputDir,
		"--output-dir", nonIncrementalDir,
		"--skip-duplicates", // Without --incremental, this should be a no-op
	)
	output, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Non-incremental mode with --skip-duplicates should succeed: %v\nOutput: %s", err, output)
	}
	t.Log("  ✓ --skip-duplicates works as no-op without --incremental")

	t.Log("✓ Incremental --skip-duplicates tests passed")
}

// verifyAPKPackageCount checks that the repository has the expected number of packages
func verifyAPKPackageCount(t *testing.T, repoDir string, expectedCount int) {
	t.Helper()

	apkindexPath := filepath.Join(repoDir, "x86_64", "APKINDEX.tar.gz")
	output, err := exec.Command("tar", "-xzf", apkindexPath, "-O", "APKINDEX").Output()
	if err != nil {
		t.Fatalf("Failed to extract APKINDEX: %v", err)
	}

	// Each package entry starts with a "P:" (package name) line
	packageCount := 0
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "P:") {
			packageCount++
		}
	}
	if packageCount != expectedCount {
		t.Errorf("Expected %d packages in repository, found %d", expectedCount, packageCount)
	}
}

// copyFile copies a file from src to dst
func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0644)
}
