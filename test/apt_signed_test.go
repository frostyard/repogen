package test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestAPTSignedBy downloads both package architectures through real APT.
// APT skips binary-all if Release does not advertise all, even when update succeeds.
func TestAPTSignedBy(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping APT integration in short mode")
	}
	for _, tool := range []string{"apt-get", "dpkg-deb", "gpg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("APT integration requires %s: %v", tool, err)
		}
	}

	work := t.TempDir()
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	run := func(cmd *exec.Cmd) {
		t.Helper()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
		t.Logf("%s\n%s", cmd, out)
	}

	input := filepath.Join(work, "debs")
	mkdir(input)
	arches := []string{"amd64", "all"}
	for _, arch := range arches {
		pkg := "repogen-apt-" + arch
		staging := filepath.Join(work, pkg)
		control := filepath.Join(staging, "DEBIAN")
		mkdir(control)
		write(filepath.Join(control, "control"), fmt.Sprintf(`Package: %s
Version: 1.0
Architecture: %s
Maintainer: Test <test@example.invalid>
Description: Signed APT integration package
`, pkg, arch))
		run(exec.CommandContext(t.Context(), "dpkg-deb", "--build", "--root-owner-group",
			staging, filepath.Join(input, pkg+"_1.0_"+arch+".deb")))
	}

	bin := filepath.Join(work, "repogen")
	run(exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../cmd/repogen"))
	repo := filepath.Join(work, "repo")
	keys := filepath.Join("fixtures", "gpg-keys")
	run(exec.CommandContext(t.Context(), bin, "generate", "--input-dir", input, "--output-dir", repo,
		"--codename", "testing", "--arch", "amd64,all", "--gpg-key", filepath.Join(keys, "test-key.asc")))

	root := filepath.Join(work, "apt")
	for _, dir := range []string{
		"etc/apt/apt.conf.d", "etc/apt/keyrings", "etc/apt/preferences.d",
		"var/lib/dpkg", "var/lib/apt/lists/partial", "var/cache/apt/archives/partial",
	} {
		mkdir(filepath.Join(root, dir))
	}
	status := filepath.Join(root, "var/lib/dpkg/status")
	write(status, "")
	keyring := filepath.Join(root, "etc/apt/keyrings/repogen-test.asc")
	write(filepath.Join(root, "etc/apt/sources.list"), fmt.Sprintf("deb [signed-by=%s] file:%s testing main\n", keyring, repo))

	// Load configuration before APT looks for apt.conf and apt.conf.d, so
	// it never uses the host's sources, trust, state, caches, or hooks.
	conf := filepath.Join(root, "apt.conf")
	write(conf, fmt.Sprintf(`Dir %q;
Dir::State::status %q;
APT::Architecture "amd64";
APT::Architectures { "amd64"; };
`, root, status))
	apt := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), "apt-get", args...)
		cmd.Dir = work
		cmd.Env = append(cmd.Environ(), "APT_CONFIG="+conf)
		return cmd
	}

	run(apt("--version"))
	out, err := apt("update", "--error-on=any").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 100 {
		t.Fatalf("expected APT to reject the repository without the scoped key: %v\n%s", err, out)
	}
	t.Logf("APT rejected the repository without the scoped key:\n%s", out)
	write(keyring, string(read(filepath.Join(keys, "test-key-pub.asc"))))
	run(apt("update", "--error-on=any"))
	for _, arch := range arches {
		pkg := "repogen-apt-" + arch
		run(apt("download", pkg+"=1.0"))
		filename := pkg + "_1.0_" + arch + ".deb"
		if !bytes.Equal(read(filepath.Join(work, filename)), read(filepath.Join(input, filename))) {
			t.Errorf("downloaded %s differs from input", filename)
		}
	}
}
