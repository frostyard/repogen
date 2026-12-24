// Package baseline holds the repository-baseline contract tests
// (frostyard/core ADR-0071, "hold every code repository to one baseline").
//
// One test per baseline row, each reading the live tree through
// `git ls-files`:
//
//	B1  AGENTS.md is canonical; the ACMM aliases are symlinks to it, and
//	    CONTRIBUTING.md is a tracked regular file
//	B2  .memory/corrections/ holds 1 canonical file for each record, and
//	    the retired .memory/corrections.jsonl is absent
//	B3  docs/README.md, docs/org-adrs.md and a TEMPLATE.md per category
//	B4  one tool pin (mise.toml), the gate triad, no second linter pin
//	B5  SHA-pinned actions with a version comment and 1 SHA for each action
//	    (core ADR-0021, ADR-0090), least-privilege permissions, no persisted checkout credentials
//	B6  risk paths: the spec, the caller, and a glob matcher
//	B7  the pull request template asks for a risk tier
//	B8  .svu.yml names the tag pattern; only a clean, gated main can be tagged
//	B9  the docs site: site/, a hash-locked Python lock, the site targets and
//	    workflow, the README link, and no docs/guides/
//	B10 the LICENSE is present and holds the MIT text
//	B12 CI runs `make ci` on pull requests and merge-queue entries
//	B13 Dependabot covers every ecosystem in the tree
//	B14 SECURITY.md names the private reporting channel
//	B15 no CODEOWNERS file
//	B16 no stray agent directories, a minimal .claude/
//	B17 the README is a `tool` README within 1000 words
//
// B11 (Go version) is not checked here: it is a follow-up change that this
// repository does not carry yet.
//
// This package is test-only. It uses the standard library and gopkg.in/yaml.v3,
// which keeps the line comment of a uses: value (core ADR-0090).
package baseline

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// repoRoot returns the absolute repository root.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root %s has no go.mod: %v", root, err)
	}
	return root
}

// trackedFiles lists the tracked files of the repository, in git order.
func trackedFiles(t *testing.T) []string {
	t.Helper()
	root := repoRoot(t)
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files in %s: %v", root, err)
	}
	var files []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			files = append(files, name)
		}
	}
	if len(files) == 0 {
		t.Fatalf("git ls-files in %s returned no file", root)
	}
	return files
}

func trackedSet(t *testing.T) map[string]bool {
	t.Helper()
	set := make(map[string]bool)
	for _, name := range trackedFiles(t) {
		set[name] = true
	}
	return set
}

// readRepoFile reads one repository file.
func readRepoFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

// ---- B1: one canonical instruction file, committed relative symlinks. ----

func TestRepositoryBaselineB1CanonicalAgentFile(t *testing.T) {
	root := repoRoot(t)

	agents := filepath.Join(root, "AGENTS.md")
	info, err := os.Lstat(agents)
	if err != nil {
		t.Fatalf("lstat AGENTS.md: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("AGENTS.md must be a regular file, got mode %s", info.Mode())
	}

	// The contributor guide is a file of its own, not an alias (ADR-0020).
	guide, err := os.Lstat(filepath.Join(root, "CONTRIBUTING.md"))
	if err != nil {
		t.Fatalf("lstat CONTRIBUTING.md: %v", err)
	}
	staged, err := exec.Command("git", "-C", root, "ls-files", "-s", "--", "CONTRIBUTING.md").Output()
	if err != nil {
		t.Fatalf("git ls-files -s CONTRIBUTING.md: %v", err)
	}
	if !guide.Mode().IsRegular() || !strings.HasPrefix(string(staged), "100644 ") || !strings.HasSuffix(string(staged), "\tCONTRIBUTING.md\n") {
		t.Errorf("CONTRIBUTING.md must be a tracked regular file (100644), got mode %s, index %q", guide.Mode(), staged)
	}

	for _, alias := range []string{
		"CLAUDE.md",
		"GEMINI.md",
		".cursorrules",
		".github/copilot-instructions.md",
	} {
		aliasPath := filepath.Join(root, alias)
		info, err := os.Lstat(aliasPath)
		if err != nil {
			t.Fatalf("lstat %s: %v", alias, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s must be a symlink to AGENTS.md (ADR-0012), got mode %s", alias, info.Mode())
			continue
		}
		target, err := filepath.EvalSymlinks(aliasPath)
		if err != nil {
			t.Errorf("resolve symlink %s: %v", alias, err)
			continue
		}
		if absTarget, err := filepath.Abs(target); err != nil || absTarget != agents {
			t.Errorf("%s must resolve to %s, got %s", alias, agents, target)
		}
	}
}

// ---- B2: the corrections inbox, 1 canonical file for each record. ----

func TestRepositoryBaselineB2CorrectionsSchema(t *testing.T) {
	records, problems := correctionsProblems(repoRoot(t))
	for _, problem := range problems {
		t.Errorf("B2: %s", problem)
	}
	t.Logf("%d corrections records", records)
}

// The corrections inbox (core ADR-0018, ADR-0081): the rules of core's
// scripts/check-corrections.mjs (v2, without --base).
const (
	correctionsOld     = ".memory/corrections.jsonl"
	correctionsDir     = ".memory/corrections"
	correctionsSlugMax = 60
)

var (
	correctionsName = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})-([a-z0-9]+(?:-[a-z0-9]+)*)\.json$`)
	correctionsDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	correctionsKeys = []string{"date", "scope", "correction", "evidence", "promoted_to"}
)

// correctionRecord is a record whose 5 fields are strings: the values in the
// canonical order, as the UTF-16 code units that JSON.parse gives, so a lone
// surrogate stays as it is.
type correctionRecord struct {
	Date   string
	Values [5][]uint16
}

// correctionMember is 1 top-level member of a JSON object text: its name as
// UTF-16 code units, and the raw JSON text of its value.
type correctionMember struct {
	Name  []uint16
	Value []byte
}

// correctionsProblems checks the corrections inbox under root: .memory is
// not a symbolic link, the retired .memory/corrections.jsonl is absent, and
// .memory/corrections/ is a real folder that holds only record files and an
// optional empty .gitkeep. It returns the number of records and 1 problem for
// each rule a file breaks; each problem names the file.
func correctionsProblems(root string) (int, []string) {
	// A symbolic link at .memory would move the records out of the path that
	// core's check reads, so it fails before either form is read.
	if info, err := os.Lstat(filepath.Join(root, ".memory")); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return 0, []string{".memory: symbolic link, not followed"}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, []string{fmt.Sprintf(".memory: %v", err)}
	}
	if _, err := os.Lstat(filepath.Join(root, correctionsOld)); err == nil {
		return 0, []string{correctionsOld + " is retired; add a file under " + correctionsDir + "/"}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, []string{fmt.Sprintf("%s: %v", correctionsOld, err)}
	}
	folder := filepath.Join(root, correctionsDir)
	info, err := os.Lstat(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, []string{correctionsDir + ": folder is missing"}
	case err != nil:
		return 0, []string{fmt.Sprintf("%s: %v", correctionsDir, err)}
	case info.Mode()&fs.ModeSymlink != 0:
		return 0, []string{correctionsDir + ": symbolic link, not followed"}
	case !info.IsDir():
		return 0, []string{correctionsDir + ": not a folder"}
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return 0, []string{fmt.Sprintf("%s: %v", correctionsDir, err)}
	}
	records := 0
	var problems []string
	for _, entry := range entries {
		record, found := correctionFileProblems(folder, entry.Name())
		if record {
			records++
		}
		problems = append(problems, found...)
	}
	return records, problems
}

// correctionFileProblems checks 1 entry of the folder. record is true for a
// file with a record name.
func correctionFileProblems(folder, name string) (record bool, problems []string) {
	where := correctionsDir + "/" + name
	fail := func(format string, args ...any) {
		problems = append(problems, where+": "+fmt.Sprintf(format, args...))
	}
	info, err := os.Lstat(filepath.Join(folder, name))
	switch {
	case err != nil:
		fail("%v", err)
		return false, problems
	case info.Mode()&fs.ModeSymlink != 0:
		fail("symbolic link, not followed")
		return false, problems
	case !info.Mode().IsRegular():
		fail("not a regular file")
		return false, problems
	}
	if name == ".gitkeep" {
		if info.Size() != 0 {
			fail(".gitkeep is not empty")
		}
		return false, problems
	}
	match := correctionsName.FindStringSubmatch(name)
	if match == nil {
		fail("bad file name (want <date>-<slug>.json)")
		return false, problems
	}
	if len(match[2]) > correctionsSlugMax {
		fail("slug longer than %d characters", correctionsSlugMax)
	}
	data, err := os.ReadFile(filepath.Join(folder, name))
	if err != nil {
		fail("%v", err)
		return true, problems
	}
	if !utf8.Valid(data) {
		fail("invalid UTF-8")
		return true, problems
	}
	found, parsed := correctionRecordProblems(data)
	for _, problem := range found {
		fail("%s", problem)
	}
	if parsed == nil {
		return true, problems
	}
	if match[1] != parsed.Date {
		fail("name date %s does not equal date %s", match[1], parsed.Date)
	}
	if !bytes.Equal(correctionCanonical(parsed), data) {
		fail("not in canonical form")
	}
	return true, problems
}

// correctionRecordProblems checks the content of 1 record: 1 JSON object,
// no duplicate key, exactly the 5 string fields, a real date and no empty
// scope, correction or evidence. The record is nil unless all 5 fields are
// strings; as in JSON.parse, the last of duplicate members gives the value.
func correctionRecordProblems(data []byte) ([]string, *correctionRecord) {
	if !json.Valid(data) {
		return []string{"invalid JSON"}, nil
	}
	if start := jsonSkipSpace(data, 0); data[start] != '{' {
		return []string{"not a plain object"}, nil
	}
	var problems []string
	members := correctionMembers(data)
	seen := map[string]int{}
	var names, duplicates []string
	values := map[string][]byte{}
	for _, member := range members {
		name := jsonNameText(member.Name)
		names = append(names, name)
		values[name] = member.Value
		seen[name]++
		if seen[name] == 2 {
			duplicates = append(duplicates, name)
		}
	}
	if len(duplicates) > 0 {
		problems = append(problems, "duplicate key(s): "+strings.Join(duplicates, ", "))
	}
	var missing, unknown []string
	for _, key := range correctionsKeys {
		if _, ok := values[key]; !ok {
			missing = append(missing, key)
		}
	}
	for _, name := range names {
		if !slices.Contains(correctionsKeys, name) && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
	}
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, "missing key(s): "+strings.Join(missing, ", "))
	}
	if len(unknown) > 0 {
		parts = append(parts, "unknown key(s): "+strings.Join(unknown, ", "))
	}
	if len(parts) > 0 {
		problems = append(problems, strings.Join(parts, "; "))
	}
	var record correctionRecord
	text := map[string]string{}
	for i, key := range correctionsKeys {
		raw, ok := values[key]
		if !ok {
			continue
		}
		if raw[0] != '"' {
			problems = append(problems, "value for "+key+" is not a string")
			continue
		}
		record.Values[i] = jsonStringUnits(raw)
		// A lone surrogate becomes U+FFFD here; that changes neither the date
		// rule nor the empty-text rule.
		text[key] = string(utf16.Decode(record.Values[i]))
	}
	if date, ok := text["date"]; ok && !validCorrectionDate(date) {
		problems = append(problems, "invalid date: "+date)
	}
	for _, key := range []string{"scope", "correction", "evidence"} {
		if s, ok := text[key]; ok && strings.TrimFunc(s, isJSSpace) == "" {
			problems = append(problems, key+" is empty")
		}
	}
	if len(text) != len(correctionsKeys) {
		return problems, nil
	}
	record.Date = text["date"]
	return problems, &record
}

// correctionCanonical returns the canonical bytes of a record (core
// ADR-0081): JSON.stringify of the 5 fields in the canonical order, with a
// 2-space indent and 1 final newline.
func correctionCanonical(record *correctionRecord) []byte {
	var out bytes.Buffer
	out.WriteString("{\n")
	for i, key := range correctionsKeys {
		out.WriteString("  ")
		out.Write(jsonStringify(utf16.Encode([]rune(key))))
		out.WriteString(": ")
		out.Write(jsonStringify(record.Values[i]))
		if i < len(correctionsKeys)-1 {
			out.WriteByte(',')
		}
		out.WriteByte('\n')
	}
	out.WriteString("}\n")
	return out.Bytes()
}

// correctionMembers lists the top-level members of a valid JSON object text
// in order, duplicates kept: JSON.parse keeps only the last of duplicate
// names. The text must pass json.Valid.
func correctionMembers(data []byte) []correctionMember {
	i := jsonSkipSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return nil
	}
	i = jsonSkipSpace(data, i+1)
	var members []correctionMember
	for i < len(data) && data[i] == '"' {
		end := jsonStringEnd(data, i)
		name := jsonStringUnits(data[i:end])
		i = jsonSkipSpace(data, end)
		if i >= len(data) || data[i] != ':' {
			return members
		}
		start := jsonSkipSpace(data, i+1)
		i = jsonValueEnd(data, start)
		members = append(members, correctionMember{Name: name, Value: data[start:i]})
		i = jsonSkipSpace(data, i)
		if i < len(data) && data[i] == ',' {
			i = jsonSkipSpace(data, i+1)
		}
	}
	return members
}

// jsonSkipSpace returns the index of the first byte at or after i that is
// not JSON whitespace.
func jsonSkipSpace(data []byte, i int) int {
	for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\n' || data[i] == '\r') {
		i++
	}
	return i
}

// jsonStringEnd returns the index after the closing quote of the JSON string
// that starts at data[i].
func jsonStringEnd(data []byte, i int) int {
	for j := i + 1; j < len(data); j++ {
		switch data[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
	return len(data)
}

// jsonValueEnd returns the index after the JSON value that starts at data[i].
func jsonValueEnd(data []byte, i int) int {
	depth := 0
	for i < len(data) {
		switch c := data[i]; {
		case c == '"':
			i = jsonStringEnd(data, i)
			if depth == 0 {
				return i
			}
			continue
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			if depth == 0 {
				return i
			}
			depth--
			if depth == 0 {
				return i + 1
			}
		case depth == 0 && (c == ',' || c == ' ' || c == '\t' || c == '\n' || c == '\r'):
			return i
		}
		i++
	}
	return i
}

// jsonStringUnits decodes a valid JSON string token, quotes included, to
// UTF-16 code units, as JSON.parse does: each \uXXXX escape gives its 1 unit
// as it is, so a lone surrogate stays, and 2 escapes of a surrogate pair give
// the pair.
func jsonStringUnits(token []byte) []uint16 {
	if len(token) < 2 {
		return nil
	}
	body := token[1 : len(token)-1]
	units := make([]uint16, 0, len(body))
	for i := 0; i < len(body); {
		c := body[i]
		if c != '\\' {
			r, size := utf8.DecodeRune(body[i:])
			units = utf16.AppendRune(units, r)
			i += size
			continue
		}
		if i+1 >= len(body) {
			break
		}
		switch body[i+1] {
		case 'b':
			units = append(units, '\b')
		case 'f':
			units = append(units, '\f')
		case 'n':
			units = append(units, '\n')
		case 'r':
			units = append(units, '\r')
		case 't':
			units = append(units, '\t')
		case 'u':
			var unit uint16
			for _, h := range body[i+2 : min(i+6, len(body))] {
				unit = unit<<4 | uint16(jsonHexValue(h))
			}
			units = append(units, unit)
			i += 6
			continue
		default: // '"', '\\' and '/' stand for themselves.
			units = append(units, uint16(body[i+1]))
		}
		i += 2
	}
	return units
}

// jsonHexValue is the value of 1 hexadecimal digit, in either case.
func jsonHexValue(h byte) byte {
	switch {
	case h >= '0' && h <= '9':
		return h - '0'
	case h >= 'a' && h <= 'f':
		return h - 'a' + 10
	case h >= 'A' && h <= 'F':
		return h - 'A' + 10
	}
	return 0
}

// jsonStringify writes UTF-16 code units as JSON.stringify writes a string,
// in UTF-8: it escapes only '"', '\\' and the characters below U+0020 (\b,
// \t, \n, \f and \r by name, the others as \u00xx in lowercase hex), and a
// lone surrogate as \udxxx in lowercase hex. Every other character, U+2028
// and U+2029 included, is written as itself; a surrogate pair is 1 character.
func jsonStringify(units []uint16) []byte {
	const hexDigits = "0123456789abcdef"
	out := []byte{'"'}
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case utf16.IsSurrogate(rune(u)):
			if u < 0xdc00 && i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff {
				out = utf8.AppendRune(out, utf16.DecodeRune(rune(u), rune(units[i+1])))
				i++
				continue
			}
			out = append(out, '\\', 'u', hexDigits[u>>12], hexDigits[u>>8&0xf], hexDigits[u>>4&0xf], hexDigits[u&0xf])
		case u == '"':
			out = append(out, '\\', '"')
		case u == '\\':
			out = append(out, '\\', '\\')
		case u == '\b':
			out = append(out, '\\', 'b')
		case u == '\t':
			out = append(out, '\\', 't')
		case u == '\n':
			out = append(out, '\\', 'n')
		case u == '\f':
			out = append(out, '\\', 'f')
		case u == '\r':
			out = append(out, '\\', 'r')
		case u < 0x20:
			out = append(out, '\\', 'u', '0', '0', hexDigits[u>>4], hexDigits[u&0xf])
		default:
			out = utf8.AppendRune(out, rune(u))
		}
	}
	return append(out, '"')
}

// jsonNameText is a member name as text, for the key checks and messages: the
// JSON.stringify form without its quotes. Unlike a Go string, it keeps 2
// different lone surrogates apart, as core's JSON.parse does.
func jsonNameText(units []uint16) string {
	quoted := jsonStringify(units)
	return string(quoted[1 : len(quoted)-1])
}

// validCorrectionDate is true for a YYYY-MM-DD date that is on the calendar.
func validCorrectionDate(date string) bool {
	if !correctionsDate.MatchString(date) {
		return false
	}
	parsed, err := time.Parse("2006-01-02", date)
	// Core's Date.UTC maps years 0-99 to 1900-1999, so it rejects them.
	return err == nil && parsed.Year() >= 100
}

// isJSSpace is true for the characters that JavaScript's String.prototype.trim
// removes: a lone "\r" and a byte-order mark are whitespace to core's check.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00a0', '\u1680', '\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	}
	return r >= '\u2000' && r <= '\u200a'
}

// correctionText is a canonical record with the given date and evidence.
func correctionText(date, evidence string) string {
	return "{\n  \"date\": \"" + date + "\",\n  \"scope\": \"s\",\n  \"correction\": \"c\",\n  \"evidence\": \"" +
		evidence + "\",\n  \"promoted_to\": \"\"\n}\n"
}

func TestCorrectionsProblems(t *testing.T) {
	const good = "2026-11-06-a-record.json"
	write := func(t *testing.T, root, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, correctionsDir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// evidence writes a record with the given evidence text, as JSON.
	evidence := func(text string) func(t *testing.T, root string) {
		return func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", text))
		}
	}
	tests := []struct {
		name    string
		setup   func(t *testing.T, root string)
		want    string // "" for a pass
		notWant string // a problem text that must not appear; "" for none
	}{
		{"a canonical record passes", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "e"))
		}, "", ""},
		{"control characters and non-ASCII text in the JavaScript form pass", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06",
				"tab\\t nl\\n bs\\b ff\\f ctl\\u0001 del\x7f quote\\\" \u00e9 \U0001f600"))
		}, "", ""},
		{"only an empty .gitkeep passes", func(t *testing.T, root string) {
			write(t, root, ".gitkeep", "")
		}, "", ""},
		{"the retired file fails", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "e"))
			if err := os.WriteFile(filepath.Join(root, correctionsOld), []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, ".memory/corrections.jsonl is retired", ""},
		{"a missing folder fails", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, correctionsDir)); err != nil {
				t.Fatal(err)
			}
		}, ".memory/corrections: folder is missing", ""},
		{"a folder symlink fails", func(t *testing.T, root string) {
			memory := filepath.Join(root, ".memory")
			if err := os.Rename(filepath.Join(memory, "corrections"), filepath.Join(memory, "elsewhere")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere", filepath.Join(memory, "corrections")); err != nil {
				t.Fatal(err)
			}
		}, ".memory/corrections: symbolic link", ""},
		{"a .memory symlink fails", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "e"))
			if err := os.Rename(filepath.Join(root, ".memory"), filepath.Join(root, "inbox")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("inbox", filepath.Join(root, ".memory")); err != nil {
				t.Fatal(err)
			}
		}, ".memory: symbolic link, not followed", ""},
		{"a bad file name fails", func(t *testing.T, root string) {
			write(t, root, "2026-11-06-Bad_Name.json", correctionText("2026-11-06", "e"))
		}, "2026-11-06-Bad_Name.json: bad file name", ""},
		{"a long slug fails", func(t *testing.T, root string) {
			write(t, root, "2026-11-06-"+strings.Repeat("a", 61)+".json", correctionText("2026-11-06", "e"))
		}, strings.Repeat("a", 61) + ".json: slug longer than 60 characters", ""},
		{"a name date that differs fails", func(t *testing.T, root string) {
			write(t, root, "2026-11-07-a-record.json", correctionText("2026-11-06", "e"))
		}, "2026-11-07-a-record.json: name date 2026-11-07 does not equal date 2026-11-06", ""},
		{"a compact record fails", func(t *testing.T, root string) {
			write(t, root, good, `{"date":"2026-11-06","scope":"s","correction":"c","evidence":"e","promoted_to":""}`+"\n")
		}, good + ": not in canonical form", ""},
		// The canonical bytes are JSON.stringify's (core ADR-0081): each rule
		// has a raw form that passes and an escaped form that fails.
		{"a raw U+2028 passes", evidence("e \u2028"), "", ""},
		{"an escaped U+2028 fails", evidence(`e \u2028`), good + ": not in canonical form", ""},
		{"a raw U+2029 passes", evidence("e \u2029"), "", ""},
		{"an escaped U+2029 fails", evidence(`e \u2029`), good + ": not in canonical form", ""},
		{"a lone lead surrogate in lowercase hex passes", evidence(`e \ud800`), "", ""},
		{"a lone lead surrogate in uppercase hex fails", evidence(`e \uD800`), good + ": not in canonical form", ""},
		{"a lone trail surrogate passes", evidence(`e \udc00`), "", ""},
		{"a raw emoji passes", evidence("e \U0001f600"), "", ""},
		{"an emoji as an escaped surrogate pair fails", evidence(`e \ud83d\ude00`), good + ": not in canonical form", ""},
		{"raw <>&/ passes", evidence("e <>&/"), "", ""},
		{"an escaped < fails", evidence(`e \u003c`), good + ": not in canonical form", ""},
		{"an escaped / fails", evidence(`e \/`), good + ": not in canonical form", ""},
		{"a raw U+007F passes", evidence("e \x7f"), "", ""},
		{"a control character in lowercase hex passes", evidence(`e \u001f`), "", ""},
		{"a control character in uppercase hex fails", evidence(`e \u001F`), good + ": not in canonical form", ""},
		{"a newline as \\n passes", evidence(`e \n`), "", ""},
		{"a newline as \\u000a fails", evidence(`e \u000a`), good + ": not in canonical form", ""},
		{"a carriage return as \\r passes", evidence(`e \r`), "", ""},
		{"a carriage return as \\u000d fails", evidence(`e \u000d`), good + ": not in canonical form", ""},
		{"a carriage return as \\u000D fails", evidence(`e \u000D`), good + ": not in canonical form", ""},
		{"a backslash as \\\\ passes", evidence(`e \\`), "", ""},
		{"a backslash as \\u005c fails", evidence(`e \u005c`), good + ": not in canonical form", ""},
		{"a raw é passes", evidence("e \u00e9"), "", ""},
		{"an escaped é fails", evidence(`e \u00e9`), good + ": not in canonical form", ""},
		{"an escaped U+007F fails", evidence(`e \u007f`), good + ": not in canonical form", ""},
		{"an escaped required name fails, but is not missing", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"), `"date"`, `"d\u0061te"`, 1))
		}, good + ": not in canonical form", "missing key"},
		{"a required name and its escaped form are duplicates", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"),
				"\"promoted_to\": \"\"", "\"promoted_to\": \"\",\n  \"d\\u0061te\": \"2026-11-06\"", 1))
		}, good + ": duplicate key(s): date", ""},
		{"a nested non-string value fails, and the other members still parse", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"),
				`"promoted_to": ""`, `"promoted_to": {"a": [1, "x\"y", {"b": null}]}`, 1))
		}, good + ": value for promoted_to is not a string", "missing key"},
		{"2 different lone surrogate names are unknown keys, not duplicates", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"),
				"\"promoted_to\": \"\"", "\"promoted_to\": \"\",\n  \"\\ud800\": \"x\",\n  \"\\udc00\": \"y\"", 1))
		}, good + ": unknown key(s): \\ud800, \\udc00", "duplicate key"},
		{"invalid JSON fails", func(t *testing.T, root string) {
			write(t, root, good, `{"date": "2026-11-06", "scope": "s"`)
		}, good + ": invalid JSON", ""},
		{"invalid UTF-8 fails", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "\xff"))
		}, good + ": invalid UTF-8", ""},
		{"a duplicate key fails", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"),
				"  \"scope\": \"s\",\n", "  \"scope\": \"s\",\n  \"scope\": \"s\",\n", 1))
		}, good + ": duplicate key(s): scope", ""},
		{"a missing key fails", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"), ",\n  \"promoted_to\": \"\"", "", 1))
		}, good + ": missing key(s): promoted_to", ""},
		{"an unknown key fails", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"),
				"\"promoted_to\": \"\"", "\"promoted_to\": \"\",\n  \"extra\": \"x\"", 1))
		}, good + ": unknown key(s): extra", ""},
		{"a non-string value fails", func(t *testing.T, root string) {
			write(t, root, good, strings.Replace(correctionText("2026-11-06", "e"),
				"\"promoted_to\": \"\"", "\"promoted_to\": 1", 1))
		}, good + ": value for promoted_to is not a string", ""},
		{"an invalid date fails", func(t *testing.T, root string) {
			write(t, root, "2026-02-30-a-record.json", correctionText("2026-02-30", "e"))
		}, "2026-02-30-a-record.json: invalid date: 2026-02-30", ""},
		// Core's Date.UTC maps years 0-99 to 1900-1999, so a year below 100 fails.
		{"the year 0000 fails", func(t *testing.T, root string) {
			write(t, root, "0000-01-01-a-record.json", correctionText("0000-01-01", "e"))
		}, "0000-01-01-a-record.json: invalid date: 0000-01-01", ""},
		{"the year 0099 fails", func(t *testing.T, root string) {
			write(t, root, "0099-12-31-a-record.json", correctionText("0099-12-31", "e"))
		}, "0099-12-31-a-record.json: invalid date: 0099-12-31", ""},
		{"the year 0100 passes", func(t *testing.T, root string) {
			write(t, root, "0100-01-01-a-record.json", correctionText("0100-01-01", "e"))
		}, "", ""},
		{"an evidence of spaces fails", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "  "))
		}, good + ": evidence is empty", ""},
		{"an evidence of a byte-order mark fails", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "\ufeff"))
		}, good + ": evidence is empty", ""},
		{"a subfolder fails", func(t *testing.T, root string) {
			if err := os.Mkdir(filepath.Join(root, correctionsDir, "2026-11-06-a-folder.json"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "2026-11-06-a-folder.json: not a regular file", ""},
		{"a record symlink fails", func(t *testing.T, root string) {
			write(t, root, good, correctionText("2026-11-06", "e"))
			if err := os.Symlink(good, filepath.Join(root, correctionsDir, "2026-11-06-a-link.json")); err != nil {
				t.Fatal(err)
			}
		}, "2026-11-06-a-link.json: symbolic link", ""},
		{"a non-empty .gitkeep fails", func(t *testing.T, root string) {
			write(t, root, ".gitkeep", "x\n")
		}, ".memory/corrections/.gitkeep: .gitkeep is not empty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, correctionsDir), 0o755); err != nil {
				t.Fatal(err)
			}
			tt.setup(t, root)
			_, problems := correctionsProblems(root)
			got := strings.Join(problems, "\n")
			if tt.notWant != "" && strings.Contains(got, tt.notWant) {
				t.Errorf("correctionsProblems = %q, want no problem with %q", got, tt.notWant)
			}
			if tt.want == "" {
				if len(problems) > 0 {
					t.Errorf("correctionsProblems = %q, want none", got)
				}
				return
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("correctionsProblems = %q, want a problem with %q", got, tt.want)
			}
		})
	}
}

// ---- B3: the four-category docs/ tree. ----

func TestRepositoryBaselineB3DocsTree(t *testing.T) {
	root := repoRoot(t)

	index := readRepoFile(t, "docs/README.md")
	if !strings.Contains(index, "org-adrs.md") {
		t.Error("docs/README.md must index org-adrs.md")
	}
	if _, err := os.Stat(filepath.Join(root, "docs/org-adrs.md")); err != nil {
		t.Errorf("docs/org-adrs.md must exist: %v", err)
	}
	for _, category := range []string{"adr", "design", "specs", "plans"} {
		template := filepath.Join(root, "docs", category, "TEMPLATE.md")
		if _, err := os.Stat(template); err != nil {
			t.Errorf("docs/%s/TEMPLATE.md must exist: %v", category, err)
		}
	}
}

// ---- B4: one tool pin and the gate triad. ----

func TestRepositoryBaselineB4ToolPinsAndGateTriad(t *testing.T) {
	tracked := trackedSet(t)
	for _, name := range []string{"mise.toml", "mise.lock"} {
		if !tracked[name] {
			t.Errorf("%s must be tracked (core ADR-0043)", name)
		}
	}

	mise := readRepoFile(t, "mise.toml")
	for _, pin := range []string{"golangci-lint", "svu"} {
		line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(pin) + ` = "`)
		if !line.MatchString(mise) {
			t.Errorf("mise.toml must pin %s", pin)
		}
	}

	makefile := readRepoFile(t, "Makefile")
	rules := rulePrerequisites(makefile)
	for _, target := range []string{"verify", "check", "ci"} {
		if _, ok := rules[target]; !ok {
			t.Errorf("Makefile has no %s: rule", target)
		}
	}
	if prereqs, ok := rules["ci"]; ok && !contains(prereqs, "verify") {
		t.Errorf("the ci: rule must depend on verify, got %q", prereqs)
	}

	for _, name := range trackedFiles(t) {
		if name == "Makefile" || !strings.HasPrefix(name, ".github/workflows/") {
			continue
		}
		if strings.Contains(readRepoFile(t, name), "golangci-lint@") {
			t.Errorf("%s pins golangci-lint a second time; mise.toml is the only pin", name)
		}
	}
}

// rulePrerequisites maps each Makefile target to its prerequisite words.
func rulePrerequisites(makefile string) map[string][]string {
	rules := make(map[string][]string)
	for _, line := range strings.Split(makefile, "\n") {
		if line == "" || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon <= 0 {
			continue
		}
		target := strings.TrimSpace(line[:colon])
		if strings.ContainsAny(target, " \t") {
			continue
		}
		if _, seen := rules[target]; seen {
			continue
		}
		rules[target] = strings.Fields(line[colon+1:])
	}
	return rules
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// ---- B5: pinned actions, least privilege, no stored credentials. ----

// Placeholder SHAs for synthetic fixtures (core ADR-0088), not live pins.
const (
	fixtureSHA    = "0123456789abcdef0123456789abcdef01234567"
	fixtureSHA2   = "89abcdef0123456789abcdef0123456789abcdef"
	corePinPrefix = "frostyard/core/.github/workflows/"
)

var (
	actionPin      = regexp.MustCompile(`^([^@]+)@([0-9a-f]{40})$`)
	versionComment = regexp.MustCompile(`^# v\d+\.\d+(\.\d+)?$`)
)

// actionPinReport is what 1 walk of the workflow and action metadata files
// found: the files read (workflows among them), the OWNER/REPO@SHA pins, the
// SHAs of each action and the problems.
type actionPinReport struct {
	files     int
	workflows int
	pins      int
	shas      map[string]map[string]string
	problems  []string
}

// actionPinFileProblems checks every uses: value of 1 file: an external ref
// is OWNER/REPO[/PATH]@SHA (core ADR-0021), and its line comment is a version
// (core ADR-0090). It records each pin's SHA for oneSHAProblems.
func actionPinFileProblems(name string, data []byte, report *actionPinReport) {
	report.files++
	if strings.HasPrefix(name, ".github/workflows/") {
		report.workflows++
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		report.problems = append(report.problems, fmt.Sprintf("parse %s: %v", name, err))
		return
	}
	if report.shas == nil {
		report.shas = make(map[string]map[string]string)
	}
	var walk func(*yaml.Node)
	walk = func(node *yaml.Node) {
		if node.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(node.Content); i += 2 {
				key, value := node.Content[i], node.Content[i+1]
				if key.Value != "uses" {
					continue
				}
				where := fmt.Sprintf("%s:%d", name, value.Line)
				if value.Kind != yaml.ScalarNode {
					report.problems = append(report.problems, fmt.Sprintf("%s: the uses: value must be a string", where))
					continue
				}
				match := actionPin.FindStringSubmatch(value.Value)
				if match == nil {
					// A composite action in .github/actions/ has no other
					// ADR-0021 check, so an external ref that is not a full SHA
					// fails here; ./local and docker:// refs are not action pins.
					if !strings.HasPrefix(value.Value, "./") && !strings.HasPrefix(value.Value, "docker://") {
						report.problems = append(report.problems, fmt.Sprintf("%s: uses: must name OWNER/REPO[/PATH]@<40-character commit SHA> (core ADR-0021), got %s", where, value.Value))
					}
					continue
				}
				report.pins++
				action, sha := match[1], match[2]
				if report.shas[action] == nil {
					report.shas[action] = make(map[string]string)
				}
				if _, seen := report.shas[action][sha]; !seen {
					report.shas[action][sha] = where
				}
				if strings.HasPrefix(action, corePinPrefix) {
					if value.LineComment == "" {
						report.problems = append(report.problems, fmt.Sprintf("%s: %s has no comment; name the core commit on main", where, action))
					}
				} else if !versionComment.MatchString(value.LineComment) {
					report.problems = append(report.problems, fmt.Sprintf("%s: %s has comment %q, want # vX.Y.Z or # vX.Y", where, action, value.LineComment))
				}
			}
		}
		for _, child := range node.Content {
			walk(child)
		}
	}
	walk(&document)
}

// oneSHAProblems checks that each action has 1 SHA across all selected files.
func oneSHAProblems(shas map[string]map[string]string) []string {
	var problems []string
	for action, set := range shas {
		if len(set) <= 1 {
			continue
		}
		var pins []string
		for sha, where := range set {
			pins = append(pins, sha+" ("+where+")")
		}
		sort.Strings(pins)
		problems = append(problems, fmt.Sprintf("%s has %d SHAs across the workflows and actions, want 1: %s", action, len(set), strings.Join(pins, ", ")))
	}
	sort.Strings(problems)
	return problems
}

// checkActionPins runs the ADR-0021 and ADR-0090 pin check over files (name
// relative to the repository root -> content) in deterministic order.
func checkActionPins(files map[string][]byte) *actionPinReport {
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	report := &actionPinReport{}
	for _, name := range names {
		actionPinFileProblems(name, files[name], report)
	}
	report.problems = append(report.problems, oneSHAProblems(report.shas)...)
	if report.workflows == 0 {
		report.problems = append(report.problems, "no workflow file under .github/workflows/")
	}
	if report.pins == 0 {
		report.problems = append(report.problems, "no OWNER/REPO@SHA action pin found: the ADR-0090 check would pass on nothing")
	}
	return report
}

func isActionPinFile(name string) bool {
	return strings.HasPrefix(name, ".github/workflows/") && (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) ||
		strings.HasPrefix(name, ".github/actions/") && (path.Base(name) == "action.yml" || path.Base(name) == "action.yaml")
}

func TestRepositoryBaselineB5ActionPins(t *testing.T) {
	files := make(map[string][]byte)
	for _, name := range trackedFiles(t) {
		if isActionPinFile(name) {
			files[name] = []byte(readRepoFile(t, name))
		}
	}
	report := checkActionPins(files)
	for _, problem := range report.problems {
		t.Error(problem)
	}
	t.Logf("checked %d files (%d workflows, %d action metadata), %d pins of %d actions",
		report.files, report.workflows, report.files-report.workflows, report.pins, len(report.shas))
	if report.files != len(files) {
		t.Errorf("checked %d files, want all %d selected", report.files, len(files))
	}
	if trackedSet(t)[".github/actions/publish-to-r2/action.yml"] && report.files == report.workflows {
		t.Error("the check read no action metadata file, but .github/actions/publish-to-r2/action.yml is tracked")
	}
}

// TestActionPinCounts pins the counts the repository test reports: every
// selected file, workflows apart, and only OWNER/REPO@SHA refs as pins.
func TestActionPinCounts(t *testing.T) {
	report := checkActionPins(map[string][]byte{
		".github/workflows/a.yml":      []byte("jobs:\n  j:\n    steps:\n      - uses: actions/checkout@" + fixtureSHA + " # v7.0.1\n      - uses: ./.github/actions/x\n"),
		".github/workflows/b.yml":      []byte("jobs:\n  j:\n    steps:\n      - uses: actions/checkout@" + fixtureSHA + " # v7.0.1\n      - uses: docker://alpine@sha256:" + strings.Repeat("0", 64) + "\n"),
		".github/actions/x/action.yml": []byte("runs:\n  using: composite\n  steps:\n    - uses: actions/setup-go@" + fixtureSHA2 + " # v5.6.0\n"),
	})
	if len(report.problems) != 0 {
		t.Fatalf("problems = %q, want none", report.problems)
	}
	if report.files != 3 || report.workflows != 2 || report.pins != 3 || len(report.shas) != 2 {
		t.Errorf("files, workflows, pins, actions = %d, %d, %d, %d; want 3, 2, 3, 2",
			report.files, report.workflows, report.pins, len(report.shas))
	}
}

func TestIsActionPinFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{".github/workflows/ci.yml", true},
		{".github/workflows/x.yaml", true},
		{".github/actions/publish-to-r2/action.yml", true},
		{".github/actions/a/b/action.yaml", true},
		{".github/actions/publish-to-r2/README.md", false},
		{".github/actions/publish-to-r2/other.yml", false},
		{".github/dependabot.yml", false},
		{"docs/x.yml", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isActionPinFile(tc.name); got != tc.want {
				t.Errorf("isActionPinFile(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestActionPinProblems(t *testing.T) {
	step := func(uses string) string { return "jobs:\n  j:\n    steps:\n      - uses: " + uses + "\n" }
	workflow := func(text string) map[string]string { return map[string]string{".github/workflows/ci.yml": text} }
	const pin = "actions/checkout@" + fixtureSHA
	const pin2 = "actions/checkout@" + fixtureSHA2
	const core = corePinPrefix + "pr-triage.yml@"
	const twoSHAs = "has 2 SHAs across the workflows and actions, want 1:"
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{name: "three-part comment", files: workflow(step(pin + " # v7.0.1"))},
		{name: "two-part comment", files: workflow(step(pin + " # v3.5"))},
		{name: "quoted value", files: workflow(step(`"` + pin + `" # v7.0.1`))},
		{name: "nested path", files: workflow(step("frostyard/repogen/.github/actions/publish-to-r2@" + fixtureSHA + " # v1.2.3"))},
		{name: "local action", files: workflow(step(pin+" # v7.0.1") + "      - uses: ./.github/actions/x\n")},
		{name: "docker action", files: workflow(step(pin+" # v7.0.1") + "      - uses: docker://alpine:latest\n")},
		{name: "core comment", files: workflow(step(core + fixtureSHA + " # frostyard/core main, 2026-11-22 (core#288)"))},
		{name: "same SHA in 2 files", files: map[string]string{".github/workflows/a.yml": step(pin + " # v7.0.1"), ".github/workflows/b.yml": step(pin + " # v7.0.1")}},
		{name: "different actions", files: workflow(step(pin+" # v7.0.1") + "      - uses: actions/setup-go@" + fixtureSHA2 + " # v3.5\n")},
		{name: "no comment", files: workflow(step(pin)), want: []string{`has comment "", want # vX.Y.Z or # vX.Y`}},
		{name: "major-only", files: workflow(step(pin + " # v7")), want: []string{`has comment "# v7"`}},
		{name: "extra text", files: workflow(step(pin + " # v7.0.1 pinned")), want: []string{`has comment "# v7.0.1 pinned"`}},
		{name: "non-core main", files: workflow(step(pin + " # main 2026-11-14")), want: []string{`has comment "# main 2026-11-14"`}},
		{name: "no v", files: workflow(step(pin + " # 7.0.1")), want: []string{`has comment "# 7.0.1"`}},
		{name: "core missing comment", files: workflow(step(core + fixtureSHA)), want: []string{"has no comment; name the core commit on main"}},
		{name: "head comment only", files: workflow("jobs:\n  j:\n    steps:\n      # v7.0.1\n      - uses: " + pin + "\n"), want: []string{`has comment ""`}},
		{name: "2 SHAs in 2 jobs", files: workflow("jobs:\n  a:\n    uses: " + pin + " # v7.0.1\n  b:\n    uses: " + pin2 + " # v7.0.2\n"), want: []string{twoSHAs}},
		{name: "2 SHAs in 2 files", files: map[string]string{".github/workflows/a.yml": step(pin + " # v7.0.1"), ".github/workflows/b.yml": step(pin2 + " # v7.0.2")}, want: []string{twoSHAs}},
		{name: "2 SHAs across workflow and composite", files: map[string]string{".github/workflows/ci.yml": step(pin + " # v7.0.1"), ".github/actions/publish-to-r2/action.yml": "runs:\n  using: composite\n  steps:\n    - uses: " + pin2 + " # v7.0.2\n"}, want: []string{twoSHAs}},
		{name: "2 core SHAs", files: workflow(step(core+fixtureSHA+" # main") + "      - uses: " + core + fixtureSHA2 + " # another main commit\n"), want: []string{twoSHAs}},
		{name: "invalid YAML", files: map[string]string{".github/workflows/bad.yml": "jobs: [", ".github/workflows/ci.yml": step(pin + " # v7.0.1")}, want: []string{"parse"}},
		{name: "empty map", files: map[string]string{}, want: []string{"no workflow file", "no OWNER/REPO@SHA action pin"}},
		{name: "action only", files: map[string]string{".github/actions/x/action.yml": step(pin + " # v7.0.1")}, want: []string{"no workflow file"}},
		{name: "tag ref in a composite action beside a valid workflow", files: map[string]string{".github/workflows/ci.yml": step(pin + " # v7.0.1"), ".github/actions/publish-to-r2/action.yml": "runs:\n  using: composite\n  steps:\n    - uses: actions/checkout@v7 # v7.0.1\n"}, want: []string{"must name OWNER/REPO[/PATH]@<40-character commit SHA> (core ADR-0021), got actions/checkout@v7"}},
		{name: "short SHA in a composite action beside a valid workflow", files: map[string]string{".github/workflows/ci.yml": step(pin + " # v7.0.1"), ".github/actions/publish-to-r2/action.yml": "runs:\n  using: composite\n  steps:\n    - uses: actions/checkout@3d3c42e # v7.0.1\n"}, want: []string{"got actions/checkout@3d3c42e"}},
		{name: "uses value that is not a string", files: workflow(step(pin+" # v7.0.1") + "      - uses: [a, b]\n"), want: []string{"the uses: value must be a string"}},
		{name: "local only", files: workflow(step("./local")), want: []string{"no OWNER/REPO@SHA action pin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := make(map[string][]byte)
			for name, text := range tc.files {
				files[name] = []byte(text)
			}
			got := checkActionPins(files).problems
			if len(got) != len(tc.want) {
				t.Fatalf("got %d problems %q, want %d %q", len(got), got, len(tc.want), tc.want)
			}
			for i, want := range tc.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("problem %d = %q, want substring %q", i, got[i], want)
				}
			}
		})
	}
}

var pinnedActionRef = regexp.MustCompile(`^[^@\s]+@[0-9a-f]{40}$`)

func TestRepositoryBaselineB5WorkflowHardening(t *testing.T) {
	workflows := 0
	for _, name := range trackedFiles(t) {
		if !strings.HasPrefix(name, ".github/workflows/") {
			continue
		}
		if !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
			continue
		}
		workflows++
		for _, issue := range workflowIssues(readRepoFile(t, name)) {
			t.Errorf("%s: %s", name, issue)
		}
	}
	if workflows == 0 {
		t.Fatal("no tracked workflow file")
	}
}

// workflowIssues reports the B5 rule violations in one workflow file.
func workflowIssues(text string) []string {
	var issues []string
	lines := yamlLines(text)

	for _, line := range lines {
		if strings.HasPrefix(line.text, "#") {
			continue
		}
		value, ok := yamlValue(line.text, "uses")
		if !ok {
			continue
		}
		if strings.HasPrefix(value, "./") {
			continue
		}
		if !pinnedActionRef.MatchString(value) {
			issues = append(issues, "uses: must name a full 40-character commit SHA (core ADR-0021), got "+value)
			continue
		}
		if !strings.Contains(line.raw, " # ") {
			issues = append(issues, "the pinned action "+value+" has no version comment")
		}
	}

	// Top-level permissions must be present, empty or read-only.
	permissionsFound := false
	for i, line := range lines {
		if line.indent != 0 {
			continue
		}
		value, ok := yamlValue(line.text, "permissions")
		if !ok {
			continue
		}
		permissionsFound = true
		switch {
		case value == "{}":
			continue
		case value != "":
			if strings.Contains(value, "write") {
				issues = append(issues, "top-level permissions grant "+value)
			}
			continue
		}
		for j := i + 1; j < len(lines) && lines[j].indent > 0; j++ {
			if strings.HasPrefix(lines[j].text, "#") {
				continue
			}
			if strings.Contains(lines[j].text, "write") {
				issues = append(issues, "top-level permissions grant "+lines[j].text)
			}
		}
	}
	if !permissionsFound {
		issues = append(issues, "the workflow has no top-level permissions: key; use permissions: {} or a read-only block")
	}

	issues = append(issues, checkoutStepsWithoutPersistCredentials(text)...)
	return issues
}

// yamlValue returns the value of a `key: value` line, trimmed and without a
// trailing comment.
func yamlValue(text, key string) (string, bool) {
	text = strings.TrimPrefix(text, "- ")
	if !strings.HasPrefix(text, key+":") {
		return "", false
	}
	value := strings.TrimSpace(strings.TrimPrefix(text, key+":"))
	if comment := strings.Index(value, " #"); comment >= 0 {
		value = strings.TrimSpace(value[:comment])
	}
	return value, true
}

type yamlLine struct {
	indent int
	text   string
	raw    string
}

// yamlLines splits text into non-blank lines with their indentation.
func yamlLines(text string) []yamlLine {
	var lines []yamlLine
	for _, raw := range strings.Split(text, "\n") {
		trimmedRight := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(trimmedRight) == "" {
			continue
		}
		indent := len(trimmedRight) - len(strings.TrimLeft(trimmedRight, " "))
		lines = append(lines, yamlLine{indent: indent, text: strings.TrimSpace(trimmedRight), raw: trimmedRight})
	}
	return lines
}

// checkoutStepsWithoutPersistCredentials reports one problem for every step
// that uses actions/checkout and does not set `persist-credentials: false` as
// a direct child of that step's own `with:` block.
//
// The scan is indentation aware: a value below `env:` or another key is not a
// child of `with:`, a commented line is ignored, and any value other than
// false fails.
func checkoutStepsWithoutPersistCredentials(text string) []string {
	lines := yamlLines(text)
	var problems []string

	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i].text, "- ") {
			continue
		}
		stepIndent := lines[i].indent
		end := i + 1
		for end < len(lines) {
			next := lines[end]
			if next.indent < stepIndent || (next.indent == stepIndent && strings.HasPrefix(next.text, "- ")) {
				break
			}
			end++
		}
		block := lines[i:end]

		checkout := false
		keyIndent := stepIndent + 2
		first := true
		for _, line := range block {
			if strings.HasPrefix(line.text, "#") {
				continue
			}
			indent := line.indent
			if strings.HasPrefix(line.text, "- ") {
				indent += 2
			}
			if first || indent < keyIndent {
				keyIndent = indent
				first = false
			}
			if value, ok := yamlValue(line.text, "uses"); ok && strings.HasPrefix(value, "actions/checkout@") {
				checkout = true
			}
		}
		if !checkout {
			continue
		}

		withIndex := -1
		for j, line := range block {
			if line.indent == keyIndent && line.text == "with:" {
				withIndex = j
				break
			}
		}
		if withIndex < 0 {
			problems = append(problems, "an actions/checkout step has no with: block with persist-credentials: false")
			continue
		}

		childIndent := -1
		ok := false
		for j := withIndex + 1; j < len(block); j++ {
			line := block[j]
			if line.indent <= keyIndent {
				break
			}
			if strings.HasPrefix(line.text, "#") {
				continue
			}
			if childIndent < 0 {
				childIndent = line.indent
			}
			if line.indent == childIndent && line.text == "persist-credentials: false" {
				ok = true
			}
		}
		if !ok {
			problems = append(problems, "an actions/checkout step must set persist-credentials: false in its with: block")
		}
	}
	return problems
}

func TestWorkflowIssues(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		wantProblem int
		wantText    string
	}{
		{
			name: "no top-level permissions key",
			text: `name: CI
on:
  push:
    branches: [main]
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
`,
			wantProblem: 1,
			wantText:    "permissions",
		},
		{
			name: "permissions: {}",
			text: `name: CI
on:
  push:
    branches: [main]
permissions: {}
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
`,
		},
		{
			name: "permissions: write-all",
			text: `name: CI
on:
  push:
    branches: [main]
permissions: write-all
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
`,
			wantProblem: 1,
			wantText:    "permissions",
		},
		{
			name: "a permissions block that writes",
			text: `name: CI
on:
  push:
    branches: [main]
permissions:
  contents: write
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
`,
			wantProblem: 1,
			wantText:    "permissions",
		},
		{
			name: "a read-only permissions block",
			text: `name: CI
on:
  push:
    branches: [main]
permissions:
  contents: read
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
`,
		},
		{
			name: "an unpinned action",
			text: `name: CI
on:
  push:
    branches: [main]
permissions: {}
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4 # v4.4.0
        with:
          persist-credentials: false
`,
			wantProblem: 1,
			wantText:    "commit SHA",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issues := workflowIssues(tc.text)
			if len(issues) != tc.wantProblem {
				t.Fatalf("got %d issue(s) %q, want %d", len(issues), issues, tc.wantProblem)
			}
			if tc.wantText == "" {
				return
			}
			if !strings.Contains(issues[0], tc.wantText) {
				t.Errorf("issue %q must mention %q", issues[0], tc.wantText)
			}
		})
	}
}

func TestCheckoutPersistCredentials(t *testing.T) {
	const withSetting = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
`
	const missing = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          fetch-depth: 0
`
	const commentedOut = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          # persist-credentials: false
          fetch-depth: 0
`
	const setToTrue = `jobs:
  ci:
    steps:
      - uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: true
`
	const underEnv = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          fetch-depth: 0
        env:
          persist-credentials: false
`
	const atStepLevel = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        persist-credentials: false
`
	const twoStepsOnlyFirst = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
      - name: Checkout the other tree
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          fetch-depth: 0
`
	const twoStepsBoth = `jobs:
  ci:
    steps:
      - name: Checkout code
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          persist-credentials: false
      - name: Checkout the other tree
        uses: actions/checkout@` + fixtureSHA + ` # v4.4.0
        with:
          fetch-depth: 0
          persist-credentials: false
`
	const notCheckout = `jobs:
  ci:
    steps:
      - name: Set up Go
        uses: actions/setup-go@` + fixtureSHA2 + ` # v5.6.0
        with:
          go-version-file: go.mod
`
	cases := []struct {
		name    string
		text    string
		wantBad int
	}{
		{"setting present", withSetting, 0},
		{"setting missing", missing, 1},
		{"commented out", commentedOut, 1},
		{"set to true", setToTrue, 1},
		{"under env", underEnv, 1},
		{"at step level outside with", atStepLevel, 1},
		{"two steps, only the first sets it", twoStepsOnlyFirst, 1},
		{"two steps, both set it", twoStepsBoth, 0},
		{"no checkout step", notCheckout, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			problems := checkoutStepsWithoutPersistCredentials(tc.text)
			if len(problems) != tc.wantBad {
				t.Fatalf("got %d problem(s) %q, want %d", len(problems), problems, tc.wantBad)
			}
		})
	}
}

// ---- B6: risk paths. ----

// riskLevels are the 4 levels of a version 2 risk-path list (core ADR-0078).
var riskLevels = map[string]bool{"L1": true, "L2": true, "L3": true, "L4": true}

var (
	// pinnedPrTriageRef is the value of the caller's `uses:` key (core ADR-0021).
	pinnedPrTriageRef = regexp.MustCompile(`^frostyard/core/\.github/workflows/pr-triage\.yml@[0-9a-f]{40}$`)
	oldCallerRef      = regexp.MustCompile(`uses: frostyard/core/\.github/workflows/risk-paths\.yml@[0-9a-f]{40}`)
	// callsKey matches a `key: value` line whose value opens a block scalar.
	callsBlockScalar = regexp.MustCompile(`^\s*(?:-\s+)?[A-Za-z0-9_.-]+:[ \t]+[|>][-+0-9]*([ \t]+#.*)?$`)
	usesKey          = regexp.MustCompile(`^uses:[ \t]*(.*)$`)
	usesComment      = regexp.MustCompile(`[ \t]+#.*$`)
	trailingComment  = regexp.MustCompile(`[ \t]+#.*$`)
)

type riskPath struct {
	Glob  string `json:"glob"`
	Level string `json:"level"`
	Why   string `json:"why"`
}

type riskPathsFile struct {
	SchemaVersion int        `json:"schema_version"`
	DefaultLevel  string     `json:"default_level"`
	Paths         []riskPath `json:"paths"`
}

func TestRepositoryBaselineB6RiskPaths(t *testing.T) {
	if !trackedSet(t)[".github/risk-paths.json"] {
		t.Fatal(".github/risk-paths.json must be tracked")
	}
	list := readRepoFile(t, ".github/risk-paths.json")
	for _, problem := range riskPathsListProblems(list) {
		t.Errorf(".github/risk-paths.json: %s", problem)
	}
	for _, problem := range riskPathsCallerProblems(readRepoFile(t, ".github/workflows/risk-paths.yml")) {
		t.Errorf(".github/workflows/risk-paths.yml: %s", problem)
	}

	var spec riskPathsFile
	if err := json.Unmarshal([]byte(list), &spec); err != nil {
		t.Fatalf("parse .github/risk-paths.json: %v", err)
	}
	for _, mustMatch := range []string{
		".github/workflows/release.yml",
		".goreleaser.yml",
		".svu.yml",
		"Makefile",
		"mise.toml",
		"mise.lock",
		".github/actions/publish-to-r2/action.yml",
		"scripts/install-release.sh",
		"scripts/upload-to-r2.sh",
		"scripts/sync-sysext-metadata.sh",
		"scripts/delete-pruned-payloads.sh",
		"internal/signer/gpg.go",
		"internal/generator/apk/generator.go",
		"internal/generator/pacman/generator.go",
		"internal/generator/sysext/generator.go",
		"internal/generator/deb/release_signature.go",
	} {
		matched := false
		for _, entry := range spec.Paths {
			if globMatch(entry.Glob, mustMatch) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("%s matches no risk glob", mustMatch)
		}
	}
}

// riskPathsListProblems validates a version 2 risk-path list against core
// docs/specs/risk-paths.md: schema_version 2, a default_level and a level on
// each entry in L1 to L4, no unknown key, no duplicate glob, and rule C with
// levels. A version 1 list fails.
func riskPathsListProblems(list string) []string {
	var problems []string
	var spec riskPathsFile
	dec := json.NewDecoder(strings.NewReader(list))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return []string{"parse: " + err.Error()}
	}
	if spec.SchemaVersion != 2 {
		problems = append(problems, fmt.Sprintf("schema_version must be 2, got %d", spec.SchemaVersion))
	}
	if !riskLevels[spec.DefaultLevel] {
		problems = append(problems, fmt.Sprintf("default_level must be 1 of L1 to L4, got %q", spec.DefaultLevel))
	}
	if len(spec.Paths) == 0 {
		problems = append(problems, "paths must not be empty")
	}
	seen := make(map[string]bool)
	for _, entry := range spec.Paths {
		if strings.TrimSpace(entry.Glob) == "" {
			problems = append(problems, "every path needs a non-empty glob")
			continue
		}
		if seen[entry.Glob] {
			problems = append(problems, fmt.Sprintf("duplicate glob %q", entry.Glob))
		}
		seen[entry.Glob] = true
		if !riskLevels[entry.Level] {
			problems = append(problems, fmt.Sprintf("glob %q needs a level in L1 to L4, got %q", entry.Glob, entry.Level))
		}
		if strings.TrimSpace(entry.Why) == "" {
			problems = append(problems, fmt.Sprintf("glob %q needs a why", entry.Glob))
		}
		if len(entry.Why) > 200 {
			problems = append(problems, fmt.Sprintf("glob %q has a why of %d characters, the limit is 200", entry.Glob, len(entry.Why)))
		}
		// Rule C: a glob that matches the list or the caller is at L1 or L2.
		for _, required := range []string{".github/risk-paths.json", ".github/workflows/risk-paths.yml"} {
			if globMatch(entry.Glob, required) && entry.Level != "L1" && entry.Level != "L2" {
				problems = append(problems, fmt.Sprintf("glob %q matches %q, so it must be L1 or L2", entry.Glob, required))
			}
		}
	}
	for _, required := range []string{".github/risk-paths.json", ".github/workflows/risk-paths.yml"} {
		if !seen[required] {
			problems = append(problems, fmt.Sprintf("risk-paths.json must list %q", required))
		}
	}
	return problems
}

// yamlStructureLines drops what is not YAML structure: a comment-only line,
// and every line of a block scalar (a line under `key: |` or `key: >`), which
// is script text and never a key. Blank lines are gone already.
func yamlStructureLines(lines []yamlLine) []yamlLine {
	var out []yamlLine
	blockIndent := -1
	for _, line := range lines {
		if strings.HasPrefix(line.text, "#") {
			continue
		}
		if blockIndent >= 0 && line.indent > blockIndent {
			continue
		}
		blockIndent = -1
		// A trailing comment is not part of a key or its value.
		line.text = strings.TrimSpace(trailingComment.ReplaceAllString(line.text, ""))
		out = append(out, line)
		if callsBlockScalar.MatchString(line.raw) {
			blockIndent = line.indent
		}
	}
	return out
}

// topLevelSection returns the lines under the first top-level `key:` of a
// workflow, up to the next top-level key.
func topLevelSection(lines []yamlLine, key string) ([]yamlLine, bool) {
	for i, line := range lines {
		if line.indent != 0 || line.text != key+":" {
			continue
		}
		var section []yamlLine
		for _, child := range lines[i+1:] {
			if child.indent == 0 {
				break
			}
			section = append(section, child)
		}
		return section, true
	}
	return nil, false
}

// childBlock returns the lines under the `name:` key of a section, and whether
// the section holds that key. The keys of a section are its least indented
// lines, so a nested key of another block is not the one found.
func childBlock(section []yamlLine, name string) ([]yamlLine, bool) {
	indent := keyIndent(section)
	for i, line := range section {
		if line.indent != indent || line.text != name+":" {
			continue
		}
		var block []yamlLine
		for _, child := range section[i+1:] {
			if child.indent <= indent {
				break
			}
			block = append(block, child)
		}
		return block, true
	}
	return nil, false
}

// keyIndent is the indent of the keys of a block: its least indented line.
func keyIndent(block []yamlLine) int {
	indent := -1
	for _, line := range block {
		if indent < 0 || line.indent < indent {
			indent = line.indent
		}
	}
	return indent
}

// blockPinsPrTriage reports whether a job calls core's pr-triage workflow at a
// full SHA from its own `uses:` key: a deeper `uses:` is not the job's.
func blockPinsPrTriage(job []yamlLine) bool {
	indent := keyIndent(job)
	for _, line := range job {
		if line.indent != indent {
			continue
		}
		m := usesKey.FindStringSubmatch(line.text)
		if m == nil {
			continue
		}
		value := strings.TrimSpace(usesComment.ReplaceAllString(m[1], ""))
		return pinnedPrTriageRef.MatchString(value)
	}
	return false
}

// blockListsLabeledType reports whether a trigger lists the type labeled.
func blockListsLabeledType(trigger []yamlLine) bool {
	indent := keyIndent(trigger)
	for _, line := range trigger {
		if line.indent != indent || !strings.HasPrefix(line.text, "types:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line.text, "types:"))
		if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
			continue
		}
		for _, name := range strings.Split(strings.Trim(value, "[]"), ",") {
			if strings.TrimSpace(name) == "labeled" {
				return true
			}
		}
	}
	return false
}

// riskPathsCallerProblems checks the pr-triage caller (core ADR-0068, ADR-0077,
// ADR-0078): it runs on pull_request_target, and its job pr-triage, inside the
// top-level `jobs:` mapping, calls core's pr-triage workflow at a full SHA with
// the labeled event under `on: pull_request_target:`. A `uses:` line of another
// job, or the same text inside a `run:` block, is not the caller. A caller that
// still calls the retired risk-paths workflow fails.
func riskPathsCallerProblems(caller string) []string {
	var problems []string
	if oldCallerRef.MatchString(caller) {
		problems = append(problems, "the caller must not call frostyard/core's retired risk-paths workflow")
	}
	lines := yamlStructureLines(yamlLines(caller))
	onSection, _ := topLevelSection(lines, "on")
	trigger, hasTrigger := childBlock(onSection, "pull_request_target")
	if !hasTrigger {
		problems = append(problems, "the caller must run on pull_request_target")
	} else if !blockListsLabeledType(trigger) {
		problems = append(problems, "the caller must run on the labeled event")
	}
	jobsSection, _ := topLevelSection(lines, "jobs")
	job, hasJob := childBlock(jobsSection, "pr-triage")
	if !hasJob {
		problems = append(problems, "the caller must use the job id pr-triage")
	} else if !blockPinsPrTriage(job) {
		problems = append(problems, "the caller must call frostyard/core's pr-triage workflow at a 40-character SHA from the job pr-triage")
	}
	return problems
}

func TestRiskPathsProblems(t *testing.T) {
	const validList = `{"schema_version": 2, "default_level": "L3", "paths": [
		{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance: the list"},
		{"glob": ".github/workflows/risk-paths.yml", "level": "L2", "why": "governance: the caller"},
		{"glob": "signing/**", "level": "L1", "why": "signing and keys"}
	]}`
	const callerPin = "frostyard/core/.github/workflows/pr-triage.yml@" + fixtureSHA
	const validCaller = `name: PR triage
on:
  pull_request_target:
    types: [opened, synchronize, reopened, edited, labeled]
permissions: {}
jobs:
  pr-triage:
    uses: ` + callerPin + ` # pinned
`
	listCases := []struct {
		name    string
		list    string
		wantBad int
	}{
		{"version 2 list", validList, 0},
		{"version 1 list", `{"schema_version": 1, "paths": [
			{"glob": ".github/risk-paths.json", "why": "governance"},
			{"glob": ".github/workflows/risk-paths.yml", "why": "governance"}
		]}`, 6},
		{"missing level", `{"schema_version": 2, "default_level": "L3", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance"},
			{"glob": ".github/workflows/risk-paths.yml", "level": "L2", "why": "governance"},
			{"glob": "signing/**", "why": "signing and keys"}
		]}`, 1},
		{"bad default_level", `{"schema_version": 2, "default_level": "L9", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance"},
			{"glob": ".github/workflows/risk-paths.yml", "level": "L2", "why": "governance"}
		]}`, 1},
		{"unknown key", `{"schema_version": 2, "default_level": "L3", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance", "owner": "x"}
		]}`, 1},
		{"caller glob at L3", `{"schema_version": 2, "default_level": "L3", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance"},
			{"glob": ".github/workflows/*.yml", "level": "L3", "why": "workflows"}
		]}`, 2},
		{"caller glob with a question mark at L3", `{"schema_version": 2, "default_level": "L3", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance: the list"},
			{"glob": ".github/workflows/risk-paths.yml", "level": "L2", "why": "governance: the caller"},
			{"glob": ".github/workflows/risk-paths.ym?", "level": "L3", "why": "governance: the caller"}
		]}`, 1},
		{"list glob with a leading double star at L3", `{"schema_version": 2, "default_level": "L3", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance: the list"},
			{"glob": ".github/workflows/risk-paths.yml", "level": "L2", "why": "governance: the caller"},
			{"glob": "**/.github/risk-paths.json", "level": "L3", "why": "governance: the list"}
		]}`, 1},
		{"list glob with a brace group at L3", `{"schema_version": 2, "default_level": "L3", "paths": [
			{"glob": ".github/risk-paths.json", "level": "L2", "why": "governance: the list"},
			{"glob": ".github/workflows/risk-paths.yml", "level": "L2", "why": "governance: the caller"},
			{"glob": ".github/{risk-paths.jso?,unused}", "level": "L3", "why": "governance: the list"}
		]}`, 1},
	}
	for _, tc := range listCases {
		t.Run(tc.name, func(t *testing.T) {
			problems := riskPathsListProblems(tc.list)
			if len(problems) != tc.wantBad {
				t.Fatalf("got %d problem(s) %q, want %d", len(problems), problems, tc.wantBad)
			}
		})
	}
	callerCases := []struct {
		name    string
		caller  string
		wantBad int
	}{
		{"pr-triage caller", validCaller, 0},
		{"inline comments on the trigger and the job", strings.NewReplacer("on:\n", "on: # events\n", "  pull_request_target:\n", "  pull_request_target: # base branch\n", "labeled]\n", "labeled] # readiness [L1]\n", "  pr-triage:\n", "  pr-triage: # core\n").Replace(validCaller), 0},
		{"caller pins risk-paths.yml", strings.Replace(validCaller, "pr-triage.yml@", "risk-paths.yml@", 1), 2},
		{"caller without the labeled event", strings.Replace(validCaller, ", labeled", "", 1), 1},
		{"caller with another job id", strings.Replace(validCaller, "  pr-triage:", "  risk-paths:", 1), 1},
		{"pinned uses under another job", `name: PR triage
on:
  pull_request_target:
    types: [opened, synchronize, reopened, edited, labeled]
permissions: {}
jobs:
  pr-triage:
    permissions:
      contents: read
    steps:
      - run: echo triage
  triage:
    permissions:
      contents: read
      pull-requests: write
    uses: ` + callerPin + `
`, 1},
		{"uses text in a run block", `name: PR triage
on:
  pull_request_target:
    types: [opened, synchronize, reopened, edited, labeled]
permissions: {}
jobs:
  pr-triage:
    runs-on: ubuntu-latest
    steps:
      - run: |
          uses: ` + callerPin + `
`, 1},
		{"job header inside a run-name block", strings.Replace(validCaller, "  pr-triage:", "  other:", 1) + `run-name: |
  pr-triage:
    uses: ` + callerPin + `
`, 1},
		{"labeled type of another trigger", `name: PR triage
on:
  pull_request:
    types: [labeled]
  pull_request_target:
    types: [opened, synchronize, reopened, edited]
permissions: {}
jobs:
  pr-triage:
    uses: ` + callerPin + `
`, 1},
		{"caller with comments before its uses", `name: PR triage
on:
  pull_request_target:
    types: [opened, synchronize, reopened, edited, labeled]
permissions: {}
jobs:
# a note at indent 0
  pr-triage:
    permissions:
      contents: read
# a note at indent 0 inside the job
  # a note at indent 2 inside the job
    # a note at indent 4, before uses
    uses: ` + callerPin + `
`, 0},
	}
	for _, tc := range callerCases {
		t.Run(tc.name, func(t *testing.T) {
			problems := riskPathsCallerProblems(tc.caller)
			if len(problems) != tc.wantBad {
				t.Fatalf("got %d problem(s) %q, want %d", len(problems), problems, tc.wantBad)
			}
		})
	}
}

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		glob  string
		path  string
		match bool
	}{
		{"scripts/*.sh", "scripts/install-release.sh", true},
		{"scripts/*.sh", "scripts/nested/install-release.sh", false},
		{"internal/signer/**", "internal/signer/gpg.go", true},
		{"internal/signer/**", "internal/signer/nested/deep/gpg.go", true},
		{"internal/signer/**", "internal/other/gpg.go", false},
		{"internal/signer/**", "internal/signer", true},
		// Unicode literals, outside and inside a brace group, and an astral
		// character: `?` is 1 code point, as in core's "u" pattern.
		{"café/**", "café/file.go", true},
		{"{café,thé}/x.go", "thé/x.go", true},
		{"caf?/x", "café/x", true},
		{"a?b", "a😀b", true},
		{"a??b", "a😀b", false},
		{"{😀,x}/*", "😀/f", true},
		{"**/.github/risk-paths.json", ".github/risk-paths.json", true},
		{".github/workflows/risk-paths.ym?", ".github/workflows/risk-paths.yml", true},
		{".github/workflows/risk-paths.ym?", ".github/workflows/risk-paths.yaml", false},
		{"a**b", "a/x/b", false},
		{"a**b", "axxb", true},
		{"**/x", "/x", true},
		{"**", "", false},
		{"{a?,b}", "ax", true},
		{"{a?,b}", "a", false},
		{"{a?,b}", "b", true},
		{".github/{risk-paths.jso?,unused}", ".github/risk-paths.json", true},
		{".github/{risk-paths.jso?,unused}", ".github/unused", true},
		{".github/{risk-paths.jso?,unused}", ".github/other.json", false},
		{"**/index.html", "index.html", true},
		{"**/index.html", "a/b/index.html", true},
		{"**/index.html", "a/b/index.htm", false},
		{"?.go", "a.go", true},
		{"?.go", "ab.go", false},
		{"{Makefile,mise.toml}", "Makefile", true},
		{"{Makefile,mise.toml}", "mise.toml", true},
		{"{Makefile,mise.toml}", "go.mod", false},
		{"internal/generator/deb/{release,release_signature}.go", "internal/generator/deb/release.go", true},
		{"internal/generator/deb/{release,release_signature}.go", "internal/generator/deb/release_signature.go", true},
		{"internal/generator/deb/{release,release_signature}.go", "internal/generator/deb/release_x.go", false},
		{".github/workflows/**", ".github/workflows/ci.yml", true},
		{".github/workflows/**", ".github/actions/ci.yml", false},
		{"Makefile", "Makefile", true},
		{"Makefile", "sub/Makefile", false},
	}
	for _, tc := range cases {
		if got := globMatch(tc.glob, tc.path); got != tc.match {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tc.glob, tc.path, got, tc.match)
		}
	}
}

// globMatch reports whether a risk glob matches a whole repository path, as
// core's matchGlob does (core scripts/lib/risk-paths.mjs): the brace groups are
// expanded first, then each expansion matches whole segments, where `**` as a
// whole segment matches 0 or more segments. An empty path matches nothing.
func globMatch(glob, name string) bool {
	if name == "" {
		return false
	}
	pathSegments := strings.Split(name, "/")
	for _, expansion := range expandBraces(glob) {
		if matchSegments(strings.Split(expansion, "/"), pathSegments) {
			return true
		}
	}
	return false
}

// expandBraces expands the `{a,b}` groups of a glob, as core's expandBraces
// does: left to right, no nesting, at least 2 alternatives, none empty, and at
// most 256 globs. A malformed group gives no expansion, so the glob matches
// nothing.
func expandBraces(glob string) []string {
	const maxBraceExpansions = 256
	var parts [][]string
	literal := ""
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '}':
			return nil
		case '{':
			end := strings.IndexByte(glob[i+1:], '}')
			if end < 0 {
				return nil
			}
			end += i + 1
			if open := strings.IndexByte(glob[i+1:], '{'); open >= 0 && i+1+open < end {
				return nil
			}
			group := strings.Split(glob[i+1:end], ",")
			if len(group) < 2 {
				return nil
			}
			for _, alternative := range group {
				if alternative == "" {
					return nil
				}
			}
			parts = append(parts, []string{literal}, group)
			literal = ""
			i = end
		default:
			// A byte slice keeps a multi-byte UTF-8 character intact.
			literal += glob[i : i+1]
		}
	}
	parts = append(parts, []string{literal})
	expansions := []string{""}
	for _, part := range parts {
		var next []string
		for _, prefix := range expansions {
			for _, alternative := range part {
				next = append(next, prefix+alternative)
			}
		}
		if len(next) > maxBraceExpansions {
			return nil
		}
		expansions = next
	}
	return expansions
}

// matchSegments matches whole segments, as core's matchSegments does: `**`
// matches 0 or more segments, and every other glob segment matches exactly 1
// path segment.
func matchSegments(globSegments, pathSegments []string) bool {
	if len(globSegments) == 0 {
		return len(pathSegments) == 0
	}
	if globSegments[0] == "**" {
		return matchSegments(globSegments[1:], pathSegments) ||
			(len(pathSegments) > 0 && matchSegments(globSegments, pathSegments[1:]))
	}
	if len(pathSegments) == 0 {
		return false
	}
	return segmentMatch(globSegments[0], pathSegments[0]) &&
		matchSegments(globSegments[1:], pathSegments[1:])
}

// segmentMatch matches 1 glob segment, as core's segmentPattern does: `*` is
// any run of characters in the segment and `?` is 1 character of the segment.
func segmentMatch(pattern, segment string) bool {
	var b strings.Builder
	b.WriteString("^")
	// Range over runes, as core's pattern (a "u" regular expression) reads
	// code points: `?` is 1 character, not 1 byte.
	for _, c := range pattern {
		switch c {
		case '*':
			b.WriteString(`[^/]*`)
		case '?':
			b.WriteString(`[^/]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false
	}
	return re.MatchString(segment)
}

// ---- B7: the pull request template asks for a risk tier. ----

func TestRepositoryBaselineB7RiskTierSection(t *testing.T) {
	template := readRepoFile(t, ".github/pull_request_template.md")
	for _, line := range strings.Split(template, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") && strings.Contains(trimmed, "Risk tier") {
			return
		}
	}
	t.Fatal(".github/pull_request_template.md needs a heading that contains \"Risk tier\" (core ADR-0019)")
}

// ---- B8: the svu configuration and make bump. ----

// TestMakefileIntegrationQuickRunsTheSuite checks that the quick target runs tests without hiding errors.
func TestMakefileIntegrationQuickRunsTheSuite(t *testing.T) {
	makefile := readRepoFile(t, "Makefile")
	if _, ok := rulePrerequisites(makefile)["test-integration-quick"]; !ok {
		t.Error("the Makefile needs a test-integration-quick: rule")
	}
	runsSuite := false
	for _, line := range makefileBodies(makefile)["test-integration-quick"] {
		modifiers := line[:len(line)-len(strings.TrimLeft(line, "@-+"))]
		fields := strings.Fields(line)
		if slices.Contains(fields, "test") && slices.Contains(fields, "./test") {
			runsSuite = true
		}
		if strings.Contains(line, "-short") {
			t.Errorf("test-integration-quick must not skip the suite with -short: %s", line)
		}
		if strings.Contains(line, "||") {
			t.Errorf("test-integration-quick must not hide failures with ||: %s", line)
		}
		if strings.Contains(modifiers, "-") {
			t.Errorf("test-integration-quick must not ignore recipe errors: %s", line)
		}
	}
	if !runsSuite {
		t.Error("test-integration-quick must run test on ./test")
	}
}

func TestRepositoryBaselineB8SvuConfig(t *testing.T) {
	tracked := trackedSet(t)
	if !tracked[".svu.yml"] {
		t.Error(".svu.yml must be tracked (core ADR-0053)")
	}
	if tracked[".svu.yaml"] {
		t.Error(".svu.yaml must not be tracked; the file is .svu.yml")
	}

	svu := readRepoFile(t, ".svu.yml")
	if !strings.Contains(svu, "tag.pattern: \"v0.*\"") {
		t.Error(".svu.yml must set tag.pattern: \"v0.*\", or svu next answers v2.0.0")
	}

	makefile := readRepoFile(t, "Makefile")
	rules := rulePrerequisites(makefile)
	for target, prerequisites := range map[string][]string{
		"bump": {"svu-version-check", "bump-main-check"},
	} {
		for _, prerequisite := range prerequisites {
			if !slices.Contains(rules[target], prerequisite) {
				t.Errorf("%s must depend on %s", target, prerequisite)
			}
		}
	}
	if _, ok := rules["bump-tag"]; ok {
		t.Error("bump-tag must not exist: bump is the only tagging path")
	}
	if slices.Contains(rules[".PHONY"], "bump-tag") {
		t.Error(".PHONY must not name bump-tag")
	}
	lines := makefileBodies(makefile)["bump"]
	if len(lines) == 0 {
		t.Fatal("bump must have a recipe")
	}
	for _, line := range lines[:len(lines)-1] {
		if !strings.HasSuffix(line, `\`) {
			t.Errorf("bump must use one shell line: %s", line)
		}
	}
	body := strings.Join(lines, "\n")
	for _, required := range []string{"set -e", "*[intq]*"} {
		if !strings.Contains(body, required) {
			t.Errorf("bump must contain %q", required)
		}
	}
	verify := strings.Index(body, "$(MAKE) --no-print-directory verify")
	tag := strings.Index(body, "git tag -a")
	if verify < 0 || tag < 0 || verify >= tag {
		t.Error("bump must run $(MAKE) --no-print-directory verify before git tag -a")
	}
	recipe := false
	for _, line := range strings.Split(makefile, "\n") {
		if strings.HasPrefix(line, "\t") && strings.Contains(line, "$(SVU) next") {
			recipe = true
			break
		}
	}
	if !recipe {
		t.Error("the bump recipe must call $(SVU) next")
	}
}

// TestRepositoryBaselineB8BumpMainCheck checks the branch and remote release guards.
func TestRepositoryBaselineB8BumpMainCheck(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := repoRoot(t)
	cases := []struct {
		name    string
		setup   func(*testing.T, string, []string)
		message string
	}{
		{name: "main equals origin/main"},
		{
			name: "feature branch",
			setup: func(t *testing.T, dir string, env []string) {
				mustRun(t, dir, env, "git", "checkout", "-q", "-b", "feature")
			},
			message: "found feature, not main",
		},
		{
			name: "detached HEAD",
			setup: func(t *testing.T, dir string, env []string) {
				mustRun(t, dir, env, "git", "checkout", "-q", "--detach")
			},
			message: "found detached HEAD, not main",
		},
		{
			name: "main ahead of origin",
			setup: func(t *testing.T, dir string, env []string) {
				mustRun(t, dir, env, "git", "commit", "-q", "--allow-empty", "-m", "ahead")
			},
			message: "is not origin/main",
		},
		{
			name: "main behind origin",
			setup: func(t *testing.T, dir string, env []string) {
				mustRun(t, dir, env, "git", "commit", "-q", "--allow-empty", "-m", "ahead")
				mustRun(t, dir, env, "git", "push", "-q", "origin", "main")
				mustRun(t, dir, env, "git", "reset", "--hard", "HEAD^")
			},
			message: "is not origin/main",
		},
		{
			name: "no origin remote",
			setup: func(t *testing.T, dir string, env []string) {
				mustRun(t, dir, env, "git", "remote", "remove", "origin")
			},
			message: "this repository has no remote named origin",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := newBumpFixture(t, root, t.TempDir())
			if tc.setup != nil {
				tc.setup(t, dir, env)
			}
			out, err := runMakeBump(t, dir, env, newFakeSVU(t), "bump-main-check")
			if tc.message == "" {
				if err != nil {
					t.Fatalf("bump-main-check must pass on current main: %v\n%s", err, out)
				}
				remote := mustCapture(t, dir, env, "git", "-C", dir, "remote", "get-url", "origin")
				if !strings.Contains(out, "fetching main from origin ("+remote+")") {
					t.Errorf("bump-main-check must identify the fetched remote:\n%s", out)
				}
				return
			}
			if err == nil {
				t.Errorf("bump-main-check must fail:\n%s", out)
			}
			if !strings.Contains(out, tc.message) {
				t.Errorf("bump-main-check must report %q:\n%s", tc.message, out)
			}
		})
	}
}

// TestRepositoryBaselineB8BumpMainCheckOutsideAGitRepository checks the diagnostic outside git.
func TestRepositoryBaselineB8BumpMainCheckOutsideAGitRepository(t *testing.T) {
	requireBumpTools(t)
	dir := t.TempDir()
	for _, name := range []string{"Makefile", "mise.toml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(readRepoFile(t, name)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := baselineEnv(t, t.TempDir(), filepath.Dir(dir))
	out, err := runMakeBump(t, dir, env, newFakeSVU(t), "bump-main-check")
	if err == nil || !strings.Contains(out, "make bump must run in a git repository") || strings.Contains(out, "detached HEAD") {
		t.Fatalf("expected a non-repository diagnostic, got %v:\n%s", err, out)
	}
}

// requireBumpTools skips the test when make or git is missing.
func requireBumpTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"make", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
}

// bumpGateEnv adds the fake svu settings (next: v0.0.1) and the fake gate
// result to env: fail "1" makes the stubbed verify fail, "" makes it pass.
func bumpGateEnv(t *testing.T, env []string, fail string) []string {
	t.Helper()
	return append(append([]string{}, env...),
		"FAKE_SVU_VERSION="+svuPinFromMise(t, repoRoot(t)),
		"FAKE_SVU_NEXT=v0.0.1", "FAKE_SVU_FAIL=", "FAKE_GATE_FAIL="+fail)
}

// TestRepositoryBaselineB8BumpTagsWhenTheGatePasses checks that make bump runs
// the gate and tags after it passes.
func TestRepositoryBaselineB8BumpTagsWhenTheGatePasses(t *testing.T) {
	requireBumpTools(t)
	dir, env := newBumpFixture(t, repoRoot(t), t.TempDir())
	out, err := runMakeBump(t, dir, bumpGateEnv(t, env, ""), newFakeSVU(t), "bump")
	gate, tag := strings.Index(out, "fake gate: verify ran"), strings.Index(out, "tagged v0.0.1")
	if err != nil || gate < 0 || tag <= gate || !tagExists(t, dir, env, "v0.0.1") {
		t.Fatalf("passing gate must precede tagging: %v\n%s", err, out)
	}
}

// TestRepositoryBaselineB8BumpRefusesAFailedGate checks that a failed verify
// stops make bump before the tag.
func TestRepositoryBaselineB8BumpRefusesAFailedGate(t *testing.T) {
	requireBumpTools(t)
	dir, env := newBumpFixture(t, repoRoot(t), t.TempDir())
	out, err := runMakeBump(t, dir, bumpGateEnv(t, env, "1"), newFakeSVU(t), "bump")
	if err == nil || !strings.Contains(out, "fake gate: verify ran") || strings.Contains(out, "tagged") || tagExists(t, dir, env, "v0.0.1") {
		t.Fatalf("failed gate must prevent tagging: %v\n%s", err, out)
	}
}

// TestRepositoryBaselineB8BumpOnBranchTagsNothing checks that a feature branch
// stops make bump before the gate runs.
func TestRepositoryBaselineB8BumpOnBranchTagsNothing(t *testing.T) {
	requireBumpTools(t)
	dir, env := newBumpFixture(t, repoRoot(t), t.TempDir())
	mustRun(t, dir, env, "git", "checkout", "-q", "-b", "feature")
	out, err := runMakeBump(t, dir, bumpGateEnv(t, env, ""), newFakeSVU(t), "bump")
	if err == nil || !strings.Contains(out, "found feature, not main") || strings.Contains(out, "fake gate: verify ran") || strings.Contains(out, "tagged") || tagExists(t, dir, env, "v0.0.1") {
		t.Fatalf("feature branch must stop before the gate: %v\n%s", err, out)
	}
}

// TestRepositoryBaselineB8BumpBypassesTagNothing checks that no separate tag
// target exists and that make -i, -n, -t, -q or an inherited MAKEFLAGS=i
// cannot tag past a failed or skipped step (issue #124).
func TestRepositoryBaselineB8BumpBypassesTagNothing(t *testing.T) {
	requireBumpTools(t)
	const refusal = "make bump refuses make -i, -n, -t and -q, which ignore or skip the gate: run plain make bump"
	cases := []struct {
		name                                             string
		args                                             []string
		feature, failGate, inherited, refused, wantError bool
	}{
		{name: "removed target", args: []string{"bump-tag"}, wantError: true},
		{name: "ignored removed target", args: []string{"-i", "bump-tag"}},
		{name: "ignored failed gate", args: []string{"-i", "bump"}, failGate: true, refused: true},
		{name: "ignored feature branch", args: []string{"-i", "bump"}, feature: true, refused: true},
		{name: "ignored passing gate", args: []string{"-i", "bump"}, refused: true},
		{name: "dry run", args: []string{"-n", "bump"}, refused: true},
		{name: "touch", args: []string{"-t", "bump"}},
		{name: "question", args: []string{"-q", "bump"}},
		{name: "inherited ignore", args: []string{"bump"}, inherited: true, failGate: true, refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := newBumpFixture(t, repoRoot(t), t.TempDir())
			if tc.feature {
				mustRun(t, dir, env, "git", "checkout", "-q", "-b", "feature")
			}
			fail := ""
			if tc.failGate {
				fail = "1"
			}
			runEnv := bumpGateEnv(t, env, fail)
			if tc.inherited {
				runEnv = append(runEnv, "MAKEFLAGS=i")
			}
			out, err := runMake(t, dir, runEnv, newFakeSVU(t), tc.args...)
			if tc.wantError && err == nil {
				t.Errorf("removed target must fail:\n%s", out)
			}
			if tc.refused && !strings.Contains(out, refusal) {
				t.Errorf("unsafe flags must be refused:\n%s", out)
			}
			if strings.Contains(out, "tagged v0.0.1") || tagExists(t, dir, env, "v0.0.1") {
				t.Errorf("bypass must not tag:\n%s", out)
			}
		})
	}
}

// TestRepositoryBaselineB8BumpRefusesADirtyTreeBeforeTheGate checks that a
// dirty tree stops make bump before the gate, so the gate checks the tagged commit.
func TestRepositoryBaselineB8BumpRefusesADirtyTreeBeforeTheGate(t *testing.T) {
	requireBumpTools(t)
	dir, env := newBumpFixture(t, repoRoot(t), t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "untracked"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runMakeBump(t, dir, bumpGateEnv(t, env, ""), newFakeSVU(t), "bump")
	if err == nil || !strings.Contains(out, "the working tree is not clean") || strings.Contains(out, "fake gate: verify ran") || tagExists(t, dir, env, "v0.0.1") {
		t.Fatalf("dirty tree must stop before the gate: %v\n%s", err, out)
	}
}

// TestRepositoryBaselineB8BumpStopsOnFailure runs the real bump recipe in a
// throwaway git repository: a failed `svu next` or `git tag` must stop it
// before it reports a tag. It never touches the real repository.
func TestRepositoryBaselineB8BumpStopsOnFailure(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := repoRoot(t)
	home := t.TempDir()
	svuPin := svuPinFromMise(t, root)
	fakeSVU := newFakeSVU(t)

	cases := []struct {
		name      string
		next      string
		fail      string
		preTag    string
		wantOK    bool
		wantTag   string
		absentTag string
	}{
		{name: "the tag already exists", next: "v0.0.1", preTag: "v0.0.1"},
		{name: "svu next is off the v0 series", next: "v2.0.0", absentTag: "v2.0.0"},
		{name: "svu next fails", fail: "1"},
		{name: "a free version is tagged", next: "v0.0.1", wantOK: true, wantTag: "v0.0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, dirEnv := newBumpFixture(t, root, home)
			if tc.preTag != "" {
				mustRun(t, dir, dirEnv, "git", "tag", "-a", tc.preTag, "-m", "pre-existing tag")
			}
			env := append(append([]string{}, dirEnv...),
				"FAKE_SVU_VERSION="+svuPin,
				"FAKE_SVU_NEXT="+tc.next,
				"FAKE_SVU_FAIL="+tc.fail,
				"FAKE_GATE_FAIL=",
			)
			out, err := runMakeBump(t, dir, env, fakeSVU, "bump")
			if tc.wantOK {
				if err != nil {
					t.Fatalf("make bump failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "tagged "+tc.wantTag) {
					t.Errorf("the run must report tagged %s:\n%s", tc.wantTag, out)
				}
				if !tagExists(t, dir, dirEnv, tc.wantTag) {
					t.Errorf("tag %s was not created", tc.wantTag)
				}
				return
			}
			if strings.Contains(out, "tagged") {
				t.Errorf("a failed bump must not report a tag:\n%s", out)
			}
			if err == nil {
				t.Fatalf("make bump must fail here:\n%s", out)
			}
			if tc.absentTag != "" && tagExists(t, dir, dirEnv, tc.absentTag) {
				t.Errorf("tag %s must not exist", tc.absentTag)
			}
		})
	}
}

// TestBumpFixtureIgnoresInheritedGitEnvironment proves a bump fixture cannot be
// redirected: with GIT_DIR, GIT_WORK_TREE and GIT_INDEX_FILE pointing at a
// decoy repository, the fixture still commits and tags in its own directory,
// and the decoy's configuration, HEAD, tags and index stay byte-identical.
func TestBumpFixtureIgnoresInheritedGitEnvironment(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := repoRoot(t)
	home := t.TempDir()
	svuPin := svuPinFromMise(t, root)

	// The decoy: the repository an inherited environment would reach.
	decoy := t.TempDir()
	decoyEnv := baselineEnv(t, home, filepath.Dir(decoy))
	mustRun(t, decoy, decoyEnv, "git", "init", "-q")
	mustRun(t, decoy, decoyEnv, "git", "config", "core.hooksPath", "/dev/null")
	mustRun(t, decoy, decoyEnv, "git", "config", "user.name", "Repogen Decoy")
	mustRun(t, decoy, decoyEnv, "git", "config", "user.email", "decoy@example.invalid")
	mustRun(t, decoy, decoyEnv, "git", "config", "commit.gpgsign", "false")
	mustRun(t, decoy, decoyEnv, "git", "config", "tag.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(decoy, "decoy.txt"), []byte("decoy\n"), 0o644); err != nil {
		t.Fatalf("write the decoy file: %v", err)
	}
	mustRun(t, decoy, decoyEnv, "git", "add", "decoy.txt")
	mustRun(t, decoy, decoyEnv, "git", "commit", "-q", "-m", "decoy")

	before := decoyState(t, decoy, decoyEnv)

	// Poison this process for the rest of the test.
	t.Setenv("GIT_DIR", filepath.Join(decoy, ".git"))
	t.Setenv("GIT_WORK_TREE", decoy)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(decoy, ".git", "index"))

	dir, dirEnv := newBumpFixture(t, root, home)
	env := append(append([]string{}, dirEnv...),
		"FAKE_SVU_VERSION="+svuPin,
		"FAKE_SVU_NEXT=v0.0.1",
		"FAKE_SVU_FAIL=",
		"FAKE_GATE_FAIL=",
	)
	out, err := runMakeBump(t, dir, env, newFakeSVU(t), "bump")
	if err != nil {
		t.Fatalf("make bump failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "tagged v0.0.1") {
		t.Errorf("the fixture must tag v0.0.1:\n%s", out)
	}
	if !tagExists(t, dir, dirEnv, "v0.0.1") {
		t.Error("the fixture repository holds no v0.0.1 tag")
	}

	after := decoyState(t, decoy, baselineEnv(t, home, filepath.Dir(decoy)))
	if before != after {
		t.Errorf("the decoy repository changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// decoyState summarises a repository: its local configuration, its HEAD, its
// tags and a digest of its index.
func decoyState(t *testing.T, dir string, env []string) string {
	t.Helper()
	config := mustCapture(t, dir, env, "git", "config", "--local", "--list")
	head := mustCapture(t, dir, env, "git", "rev-parse", "HEAD")
	tags := mustCapture(t, dir, env, "git", "tag", "-l")
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatalf("read the decoy index: %v", err)
	}
	return fmt.Sprintf("config:\n%s\nHEAD: %s\ntags:\n%s\nindex: %x", config, head, tags, sha256.Sum256(index))
}

// mustCapture runs one command and returns its trimmed output.
func mustCapture(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newFakeSVU writes an svu stand-in that reports the pinned version and, for
// `next`, the version in FAKE_SVU_NEXT, or fails when FAKE_SVU_FAIL is 1.
func newFakeSVU(t *testing.T) string {
	t.Helper()
	const script = `#!/bin/sh
case "$1" in
--version)
	echo "GitVersion:    $FAKE_SVU_VERSION"
	;;
next)
	if [ "$FAKE_SVU_FAIL" = 1 ]; then
		echo "svu: the tag list is unreadable" >&2
		exit 1
	fi
	echo "$FAKE_SVU_NEXT"
	;;
esac
exit 0
`
	fake := filepath.Join(t.TempDir(), "svu")
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatalf("write the fake svu: %v", err)
	}
	return fake
}

// baselineEnv returns the environment a bump fixture runs with.
//
// It copies os.Environ() without every GIT_* variable and without MAKEFLAGS,
// MFLAGS and MAKELEVEL. An inherited GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE,
// GIT_OBJECT_DIRECTORY, GIT_COMMON_DIR or GIT_CONFIG* would otherwise send the
// fixture's git commands to another repository. It then adds a private HOME
// with an empty global git configuration, no system configuration, no terminal
// prompt, and a ceiling directory above the fixture, so git cannot walk up out
// of the fixture either.
func baselineEnv(t *testing.T, home, ceiling string) []string {
	t.Helper()

	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("create the fixture home: %v", err)
	}
	globalConfig := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o644); err != nil {
		t.Fatalf("create the empty global git config: %v", err)
	}

	env := make([]string, 0, len(os.Environ())+6)
	for _, entry := range os.Environ() {
		name, _, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		switch {
		case strings.HasPrefix(name, "GIT_"):
			continue
		case name == "MAKEFLAGS", name == "MFLAGS", name == "MAKELEVEL",
			name == "GNUMAKEFLAGS", name == "MAKEFILES":
			// MAKEFILES names extra makefiles that make reads before the
			// fixture's own; they could add a prerequisite to bump.
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+globalConfig,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CEILING_DIRECTORIES="+ceiling,
	)
}

// TestBumpFixtureIgnoresInheritedMakefiles proves that an inherited MAKEFILES
// cannot add work to the fixture's make bump: the injected makefile would
// write a marker outside the fixture, and the marker must not appear.
func TestBumpFixtureIgnoresInheritedMakefiles(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not on PATH")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := repoRoot(t)
	home := t.TempDir()
	svuPin := svuPinFromMise(t, root)

	outside := t.TempDir()
	marker := filepath.Join(outside, "marker")
	injected := filepath.Join(outside, "injected.mk")
	rule := "bump: injected-step\ninjected-step:\n\ttouch " + marker + "\n"
	if err := os.WriteFile(injected, []byte(rule), 0o644); err != nil {
		t.Fatalf("write the injected makefile: %v", err)
	}
	t.Setenv("MAKEFILES", injected)

	dir, dirEnv := newBumpFixture(t, root, home)
	env := append(append([]string{}, dirEnv...),
		"FAKE_SVU_VERSION="+svuPin,
		"FAKE_SVU_NEXT=v0.0.1",
		"FAKE_SVU_FAIL=",
		"FAKE_GATE_FAIL=",
	)
	out, err := runMakeBump(t, dir, env, newFakeSVU(t), "bump")
	if err != nil {
		t.Fatalf("make bump failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("an inherited MAKEFILES ran a step outside the fixture:\n%s", out)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat the marker: %v", err)
	}
	if !tagExists(t, dir, dirEnv, "v0.0.1") {
		t.Error("the fixture repository holds no v0.0.1 tag")
	}
}

// svuPinFromMise reads the svu version `make svu-version-check` demands.
func svuPinFromMise(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "mise.toml"))
	if err != nil {
		t.Fatalf("read mise.toml: %v", err)
	}
	match := regexp.MustCompile(`(?m)^svu = "([^"]+)"`).FindStringSubmatch(string(data))
	if match == nil {
		t.Fatal("mise.toml pins no svu")
	}
	return match[1]
}

// newBumpFixture makes a git repository that holds a copy of the real Makefile
// and mise.toml, committed, with a clean working tree. The real gate cannot pass
// in a fixture, so it stubs only the verify rule and keeps every other line
// of the real Makefile.
func newBumpFixture(t *testing.T, root, home string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	env := baselineEnv(t, home, filepath.Dir(dir))
	for _, name := range []string{"Makefile", "mise.toml"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if name == "Makefile" {
			const rule = "verify: verify-static test-unit\n"
			if strings.Count(string(data), rule) != 1 {
				t.Fatalf("expected exactly one %q rule in Makefile", rule)
			}
			data = []byte(strings.Replace(string(data), rule, "verify:\n\t@echo \"fake gate: verify ran\"; test \"$$FAKE_GATE_FAIL\" != 1\n", 1))
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	mustRun(t, dir, env, "git", "init", "-q", "-b", "main")
	mustRun(t, dir, env, "git", "config", "core.hooksPath", "/dev/null")
	mustRun(t, dir, env, "git", "config", "user.name", "Repogen Baseline Fixture")
	mustRun(t, dir, env, "git", "config", "user.email", "baseline@example.invalid")
	mustRun(t, dir, env, "git", "config", "commit.gpgsign", "false")
	mustRun(t, dir, env, "git", "config", "tag.gpgsign", "false")
	mustRun(t, dir, env, "git", "add", "Makefile", "mise.toml")
	mustRun(t, dir, env, "git", "commit", "-q", "-m", "bump fixture")
	remote := t.TempDir()
	mustRun(t, remote, env, "git", "init", "-q", "--bare")
	mustRun(t, dir, env, "git", "remote", "add", "origin", remote)
	mustRun(t, dir, env, "git", "push", "-q", "origin", "main")
	return dir, env
}

// mustRun runs one command and fails the test when it fails.
func mustRun(t *testing.T, dir string, env []string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

// runMakeBump runs the selected make target against the fake svu.
func runMakeBump(t *testing.T, dir string, env []string, svu, target string) (string, error) {
	t.Helper()
	return runMake(t, dir, env, svu, target)
}

// runMake runs make only in the fixture, with the selected arguments and fake svu.
func runMake(t *testing.T, dir string, env []string, svu string, args ...string) (string, error) {
	t.Helper()
	makeArgs := append([]string{"-C", dir}, args...)
	makeArgs = append(makeArgs, "SVU="+svu)
	cmd := exec.Command("make", makeArgs...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// tagExists reports whether the fixture repository holds the tag.
func tagExists(t *testing.T, dir string, env []string, tag string) bool {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "tag", "-l", tag)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git tag -l %s: %v", tag, err)
	}
	return strings.TrimSpace(string(out)) == tag
}

// ---- B10: the license. ----

func TestRepositoryBaselineB10License(t *testing.T) {
	if !trackedSet(t)["LICENSE"] {
		t.Fatal("LICENSE must be tracked")
	}
	// The file is the MIT text without a title line; GitHub detects it as MIT.
	text := strings.Join(strings.Fields(readRepoFile(t, "LICENSE")), " ")
	for _, clause := range []string{
		"Permission is hereby granted, free of charge, to any person obtaining a copy of this software",
		"WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED",
	} {
		if !strings.Contains(text, clause) {
			t.Errorf("LICENSE must hold the MIT clause %q", clause)
		}
	}
}

// ---- B12: CI runs the one gate. ----

func TestRepositoryBaselineB12CIRunsMakeCI(t *testing.T) {
	if !trackedSet(t)[".github/workflows/ci.yml"] {
		t.Fatal(".github/workflows/ci.yml must be tracked (core ADR-0071 row B12)")
	}
	lines := yamlLines(readRepoFile(t, ".github/workflows/ci.yml"))

	triggers := false
	mergeGroup := false
	for i, line := range lines {
		if line.indent != 0 || line.text != "on:" {
			continue
		}
		for j := i + 1; j < len(lines) && lines[j].indent > 0; j++ {
			if strings.HasPrefix(lines[j].text, "pull_request:") {
				triggers = true
			}
			if strings.HasPrefix(lines[j].text, "merge_group:") {
				mergeGroup = true
			}
		}
	}
	if !triggers {
		t.Error("ci.yml must run on pull_request")
	}
	// The merge queue only reports the required `make ci` check when the
	// workflow also runs on merge_group (core issue #222, rule N3).
	if !mergeGroup {
		t.Error("ci.yml must run on merge_group")
	}

	gate := false
	for _, line := range lines {
		if strings.HasPrefix(line.text, "#") {
			continue
		}
		if line.text == "run: make ci" {
			gate = true
			break
		}
	}
	if !gate {
		t.Error("ci.yml must run `make ci`")
	}
}

// ---- B13: Dependabot covers every ecosystem in the tree. ----

func TestRepositoryBaselineB13DependabotCoverage(t *testing.T) {
	cases := []struct {
		name    string
		tracked []string
		config  string
		missing []string
	}{
		{
			name:    "go module and actions",
			tracked: []string{"go.mod", "main.go"},
			config:  "package-ecosystem: \"gomod\"\npackage-ecosystem: \"github-actions\"\n",
			missing: nil,
		},
		{
			name:    "actions is always required",
			tracked: []string{"README.md"},
			config:  "package-ecosystem: \"gomod\"\n",
			missing: []string{"github-actions"},
		},
		{
			name:    "npm without a config entry",
			tracked: []string{"package.json"},
			config:  "package-ecosystem: \"github-actions\"\n",
			missing: []string{"npm"},
		},
		{
			name:    "cargo, docker and actions all missing",
			tracked: []string{"Cargo.toml", "build/Dockerfile", "ops/Containerfile"},
			config:  "package-ecosystem: \"gomod\"\n",
			missing: []string{"cargo", "docker", "github-actions"},
		},
		{
			name:    "gomod missing",
			tracked: []string{"go.mod"},
			config:  "package-ecosystem: \"npm\"\n",
			missing: []string{"github-actions", "gomod"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := missingEcosystems(tc.tracked, tc.config)
			if strings.Join(got, ",") != strings.Join(tc.missing, ",") {
				t.Fatalf("missingEcosystems = %v, want %v", got, tc.missing)
			}
		})
	}

	if missing := missingEcosystems(trackedFiles(t), readRepoFile(t, ".github/dependabot.yml")); len(missing) != 0 {
		t.Fatalf("Dependabot does not cover %v", missing)
	}
}

// missingEcosystems returns the ecosystems the tree needs and the Dependabot
// configuration does not name, in alphabetical order.
func missingEcosystems(trackedPaths []string, dependabotYAML string) []string {
	required := make(map[string]bool)
	for _, name := range trackedPaths {
		switch path.Base(name) {
		case "go.mod":
			required["gomod"] = true
		case "package.json":
			required["npm"] = true
		case "Cargo.toml":
			required["cargo"] = true
		case "Dockerfile", "Containerfile":
			required["docker"] = true
		}
	}
	required["github-actions"] = true

	var missing []string
	for ecosystem := range required {
		if !strings.Contains(dependabotYAML, `"`+ecosystem+`"`) {
			missing = append(missing, ecosystem)
		}
	}
	sort.Strings(missing)
	return missing
}

// ---- B14: the security policy. ----

func TestRepositoryBaselineB14SecurityPolicy(t *testing.T) {
	tracked := trackedSet(t)
	name := ""
	for _, candidate := range []string{"SECURITY.md", ".github/SECURITY.md"} {
		if tracked[candidate] {
			name = candidate
			break
		}
	}
	if name == "" {
		t.Fatal("SECURITY.md must be tracked (core ADR-0040)")
	}
	if !strings.Contains(readRepoFile(t, name), "https://github.com/frostyard/repogen/security") {
		t.Errorf("%s must name the private reporting URL", name)
	}
}

// ---- B15: no CODEOWNERS file. ----

func TestRepositoryBaselineB15NoCodeowners(t *testing.T) {
	tracked := trackedSet(t)
	for _, name := range []string{"CODEOWNERS", ".github/CODEOWNERS", "docs/CODEOWNERS"} {
		if tracked[name] {
			t.Errorf("%s must not be tracked: ownership lives in the roster, not in the repository", name)
		}
	}
}

// ---- B16: no stray agent directories. ----

func TestRepositoryBaselineB16NoStrayAgentTrees(t *testing.T) {
	forbidden := []string{"docs/superpowers/", ".planning/", ".cursor/rules/", ".gaai/", "yeti/", "cairn/"}
	allowedClaude := map[string]bool{
		".claude/settings.json":      true,
		".claude/skills":             true,
		".claude/session-summary.md": true,
	}
	for _, name := range trackedFiles(t) {
		for _, prefix := range forbidden {
			if strings.HasPrefix(name, prefix) {
				t.Errorf("%s is in a retired agent tree; its content belongs in docs/ or .memory/", name)
			}
		}
		if strings.HasPrefix(name, ".claude/") && !allowedClaude[name] {
			t.Errorf("%s is not one of the three .claude/ paths the baseline allows", name)
		}
	}
}

// ---- B17: the README standard. ----

func TestRepositoryBaselineB17Readme(t *testing.T) {
	readme := readRepoFile(t, "README.md")
	if !strings.Contains(readme, "<!-- readme-kind: tool -->") {
		t.Error("README.md needs the line <!-- readme-kind: tool --> (core ADR-0072)")
	}
	if words := len(strings.Fields(readme)); words > 1000 {
		t.Errorf("README.md has %d words, the limit is 1000", words)
	}
	for _, drawing := range []string{"├──", "└──"} {
		if strings.Contains(readme, drawing) {
			t.Errorf("README.md must not hold a tree drawing (%q)", drawing)
		}
	}
}

// ---- B9: the documentation site (core ADR-0070, ADR-0084). ----

const siteURL = "https://frostyard.github.io/repogen/"

func TestRepositoryBaselineB9DocsSite(t *testing.T) {
	tracked := trackedFiles(t)
	set := trackedSet(t)
	for _, problem := range siteFileProblems(tracked) {
		t.Error(problem)
	}
	if !set["site/requirements.txt"] || !set["site/properdocs.yml"] ||
		!set[".github/workflows/site.yml"] {
		t.Fatal("site files are missing; later checks need them")
	}
	for _, problem := range siteLockProblems(readRepoFile(t, "site/requirements.txt")) {
		t.Errorf("site/requirements.txt: %s", problem)
	}
	for _, problem := range siteMakefileProblems(readRepoFile(t, "Makefile")) {
		t.Errorf("Makefile: %s", problem)
	}
	for _, problem := range siteWorkflowProblems(readRepoFile(t, ".github/workflows/site.yml")) {
		t.Errorf(".github/workflows/site.yml: %s", problem)
	}
	for _, problem := range siteReadmeProblems(readRepoFile(t, "README.md")) {
		t.Errorf("README.md: %s", problem)
	}
	config := readRepoFile(t, "site/properdocs.yml")
	for _, problem := range siteConfigProblems(config, tracked) {
		t.Errorf("site/properdocs.yml: %s", problem)
	}
}

// siteFileProblems checks the tracked files: the site config and lock, the
// home page, and no leftover docs/guides/ file.
func siteFileProblems(tracked []string) []string {
	var problems []string
	for _, want := range []string{
		"site/properdocs.yml",
		"site/requirements.in",
		"site/requirements.txt",
		"site/content/index.md",
		".github/workflows/site.yml",
	} {
		if !slices.Contains(tracked, want) {
			problems = append(problems, want+" must be tracked")
		}
	}
	for _, name := range tracked {
		if strings.HasPrefix(name, "docs/guides/") {
			problems = append(problems, name+": user guides live in site/content/, not docs/guides/")
		}
	}
	return problems
}

// siteLockProblems checks that every requirement of a pip lock file has at
// least 1 --hash=sha256: line, so that --require-hashes can install it.
func siteLockProblems(lock string) []string {
	var problems []string
	requirement := ""
	hashes := 0
	finish := func() {
		if requirement != "" && hashes == 0 {
			problems = append(problems, "requirement "+requirement+" has no --hash=sha256: line")
		}
	}
	count := 0
	for _, line := range strings.Split(lock, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "" || strings.HasPrefix(trimmed, "#"):
		case strings.HasPrefix(trimmed, "--hash=sha256:"):
			hashes++
		case line[0] != ' ' && line[0] != '\t':
			finish()
			requirement = strings.TrimSpace(strings.TrimSuffix(trimmed, "\\"))
			hashes = 0
			count++
		}
	}
	finish()
	if count == 0 {
		problems = append(problems, "no requirement line")
	}
	return problems
}

// siteMakefileProblems checks the site rules, the strict build and .PHONY.
func siteMakefileProblems(makefile string) []string {
	var problems []string
	rules := rulePrerequisites(makefile)
	for _, target := range []string{"site", "site-serve"} {
		if _, ok := rules[target]; !ok {
			problems = append(problems, "no rule "+target+":")
		}
	}
	if !strings.Contains(makefile, "properdocs build --strict") {
		problems = append(problems, "the site recipe must run properdocs build --strict")
	}
	phony := ""
	for _, line := range strings.Split(makefile, "\n") {
		if strings.HasPrefix(line, ".PHONY:") {
			phony += " " + strings.TrimPrefix(line, ".PHONY:")
		}
	}
	for _, target := range []string{"site", "site-serve"} {
		if !contains(strings.Fields(phony), target) {
			problems = append(problems, ".PHONY must name "+target)
		}
	}
	return problems
}

// siteWorkflowProblems checks that the workflow builds the site with make.
func siteWorkflowProblems(workflow string) []string {
	if !regexp.MustCompile(`(?m)^\s*-?\s*run:\s*make site\s*$`).MatchString(workflow) {
		return []string{"it must run `make site`"}
	}
	return nil
}

// siteReadmeProblems checks that the README links the site.
func siteReadmeProblems(readme string) []string {
	if !strings.Contains(readme, siteURL) {
		return []string{"it must link " + siteURL}
	}
	return nil
}

// siteConfigProblems checks site_url and that every page under
// site/content is named in the nav of the config.
func siteConfigProblems(config string, tracked []string) []string {
	var problems []string
	if !regexp.MustCompile(`(?m)^site_url: ` + regexp.QuoteMeta(siteURL) + `\s*$`).MatchString(config) {
		problems = append(problems, "site_url must be "+siteURL)
	}
	nav := ""
	inNav := false
	for _, line := range strings.Split(config, "\n") {
		if line == "nav:" {
			inNav = true
			continue
		}
		if inNav && line != "" && line[0] != ' ' && line[0] != '#' {
			break
		}
		if inNav {
			nav += line + "\n"
		}
	}
	if nav == "" {
		problems = append(problems, "no nav: list")
	}
	for _, name := range tracked {
		page, ok := strings.CutPrefix(name, "site/content/")
		if !ok || !strings.HasSuffix(page, ".md") {
			continue
		}
		if !regexp.MustCompile(`(?m):\s*` + regexp.QuoteMeta(page) + `\s*$`).MatchString(nav) {
			problems = append(problems, page+" is not in nav")
		}
	}
	return problems
}

func TestSiteProblems(t *testing.T) {
	goodTracked := []string{
		"site/properdocs.yml", "site/requirements.in", "site/requirements.txt",
		"site/content/index.md", ".github/workflows/site.yml", "README.md",
	}
	const goodLock = "# header\nbabel==2.18.0 \\\n    --hash=sha256:aa \\\n    --hash=sha256:bb\n    # via x\nrich==1.0 \\\n    --hash=sha256:cc\n"
	const goodMakefile = ".PHONY: all site site-serve\n\nsite: venv\n\tvenv/bin/properdocs build --strict -f site/properdocs.yml\n\nsite-serve: venv\n\tvenv/bin/properdocs serve\n"
	const goodConfig = "site_url: " + siteURL + "\nnav:\n  - Home: index.md\n  - Guides:\n      - Usage: guides/usage.md\ntheme:\n  name: materialx\n"
	with := func(list []string, extra ...string) []string {
		return append(slices.Clone(list), extra...)
	}
	without := func(list []string, drop string) []string {
		var out []string
		for _, item := range list {
			if item != drop {
				out = append(out, item)
			}
		}
		return out
	}

	cases := []struct {
		name    string
		got     []string
		wantBad int
	}{
		{"files ok", siteFileProblems(goodTracked), 0},
		{"no config", siteFileProblems(without(goodTracked, "site/properdocs.yml")), 1},
		{"no requirements.in", siteFileProblems(without(goodTracked, "site/requirements.in")), 1},
		{"no requirements.txt", siteFileProblems(without(goodTracked, "site/requirements.txt")), 1},
		{"no home page", siteFileProblems(without(goodTracked, "site/content/index.md")), 1},
		{"no workflow", siteFileProblems(without(goodTracked, ".github/workflows/site.yml")), 1},
		{"leftover guide", siteFileProblems(with(goodTracked, "docs/guides/usage.md")), 1},
		{"lock ok", siteLockProblems(goodLock), 0},
		{"lock without hash", siteLockProblems(goodLock + "idna==3.0\n"), 1},
		{"empty lock", siteLockProblems("# only a comment\n"), 1},
		{"makefile ok", siteMakefileProblems(goodMakefile), 0},
		{"no site rule", siteMakefileProblems(strings.Replace(goodMakefile, "site: venv", "docs: venv", 1)), 1},
		{"no site-serve rule", siteMakefileProblems(strings.Replace(goodMakefile, "site-serve: venv", "serve: venv", 1)), 1},
		{"not strict", siteMakefileProblems(strings.Replace(goodMakefile, " --strict", "", 1)), 1},
		{"not phony", siteMakefileProblems(strings.Replace(goodMakefile, " site-serve\n", "\n", 1)), 1},
		{"workflow ok", siteWorkflowProblems("steps:\n  - run: make site\n"), 0},
		{"workflow without make site", siteWorkflowProblems("steps:\n  - run: make ci\n"), 1},
		{"readme ok", siteReadmeProblems("See " + siteURL + "\n"), 0},
		{"readme without link", siteReadmeProblems("See the docs\n"), 1},
		{"config ok", siteConfigProblems(goodConfig, with(goodTracked, "site/content/guides/usage.md")), 0},
		{"wrong site_url", siteConfigProblems(strings.Replace(goodConfig, siteURL, "https://example.org/", 1), goodTracked), 1},
		{"page not in nav", siteConfigProblems(goodConfig, with(goodTracked, "site/content/guides/other.md")), 1},
		{"no nav", siteConfigProblems("site_url: "+siteURL+"\n", goodTracked), 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.got) != tc.wantBad {
				t.Errorf("got %d problems %q, want %d", len(tc.got), tc.got, tc.wantBad)
			}
		})
	}
}
