package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var installReleaseExamplePattern = regexp.MustCompile(`install-release\.sh\s+--github-release\s+(\S+)\s+(\S+)`)

// installReleaseTagPattern accepts an exact vMAJOR.MINOR.PATCH release tag with
// an optional prerelease suffix, for example v1.2.3-rc.1.
var installReleaseTagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)
var fullCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

const installTagDiagnostic = "is not an exact vMAJOR.MINOR.PATCH release tag with an optional prerelease suffix"

var requiredInstallExampleFiles = []string{
	"README.md",
	"site/content/getting-started/install.md",
	"site/content/guides/usage.md",
}

type installReleaseExample struct {
	file   string
	tag    string
	commit string
}

// checkInstallExamples requires exactly one --github-release example in each
// install doc and requires every example to name the same exact tag and commit.
func checkInstallExamples(root string) error {
	var examples []installReleaseExample
	for _, file := range requiredInstallExampleFiles {
		path := filepath.Join(root, file)
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("%s: cannot read required install example: %w", file, err)
		}
		matches := installReleaseExamplePattern.FindAllStringSubmatch(string(data), -1)
		if len(matches) == 0 {
			return fmt.Errorf("%s: missing required install-release.sh --github-release example", file)
		}
		if len(matches) > 1 {
			return fmt.Errorf("%s: ambiguous install-release.sh --github-release examples: found %d", file, len(matches))
		}
		tag, commit := matches[0][1], matches[0][2]
		if !installReleaseTagPattern.MatchString(tag) {
			return fmt.Errorf("%s: install example tag %q %s", file, tag, installTagDiagnostic)
		}
		if !fullCommitPattern.MatchString(commit) {
			return fmt.Errorf("%s: install example commit %q is not a full lowercase 40-character commit", file, commit)
		}
		examples = append(examples, installReleaseExample{file: file, tag: tag, commit: commit})
	}

	first := examples[0]
	for _, example := range examples[1:] {
		if example.tag != first.tag {
			return fmt.Errorf("install examples disagree on tag: %s uses %s, %s uses %s", first.file, first.tag, example.file, example.tag)
		}
		if example.commit != first.commit {
			return fmt.Errorf("install examples disagree on commit: %s uses %s, %s uses %s", first.file, first.commit, example.file, example.commit)
		}
	}
	return nil
}

func TestInstallReleaseExamplesAgree(t *testing.T) {
	root, err := getProjectRoot()
	if err != nil {
		t.Fatalf("Failed to find project root: %v", err)
	}
	if err := checkInstallExamples(root); err != nil {
		t.Fatal(err)
	}
}

func TestInstallReleaseExampleDriftIsRejected(t *testing.T) {
	const (
		tag    = "v9.9.9"
		commit = "0123456789abcdef0123456789abcdef01234567"
	)
	otherCommit := "89abcdef0123456789abcdef0123456789abcdef"
	line := func(tag, commit string) string {
		return "sudo scripts/install-release.sh --github-release " + tag + " " + commit + " amd64 /usr/local/bin/repogen\n"
	}
	writeTree := func(t *testing.T, lines map[string]string) string {
		t.Helper()
		root := t.TempDir()
		for _, file := range requiredInstallExampleFiles {
			path := filepath.Join(root, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			content, ok := lines[file]
			if !ok {
				continue
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	all := func(tag, commit string) map[string]string {
		out := make(map[string]string, len(requiredInstallExampleFiles))
		for _, file := range requiredInstallExampleFiles {
			out[file] = line(tag, commit)
		}
		return out
	}

	cases := []struct {
		name    string
		lines   map[string]string
		wantErr string
	}{
		{"matching examples", all(tag, commit), ""},
		{"matching prerelease example", all("v9.9.9-rc.1", commit), ""},
		{"malformed tag", func() map[string]string {
			out := all(tag, commit)
			out[requiredInstallExampleFiles[0]] = line("v9.9", commit)
			return out
		}(), installTagDiagnostic},
		{"tag drift", func() map[string]string {
			out := all(tag, commit)
			out[requiredInstallExampleFiles[1]] = line("v9.9.10", commit)
			return out
		}(), "disagree on tag"},
		{"commit drift", func() map[string]string {
			out := all(tag, commit)
			out[requiredInstallExampleFiles[2]] = line(tag, otherCommit)
			return out
		}(), "disagree on commit"},
		{"missing example", func() map[string]string {
			out := all(tag, commit)
			out[requiredInstallExampleFiles[0]] = "No install command here.\n"
			return out
		}(), "missing required install-release.sh --github-release example"},
		{"ambiguous example", func() map[string]string {
			out := all(tag, commit)
			out[requiredInstallExampleFiles[0]] += line(tag, commit)
			return out
		}(), "ambiguous install-release.sh --github-release examples"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkInstallExamples(writeTree(t, tc.lines))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("checkInstallExamples() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("checkInstallExamples() = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}
