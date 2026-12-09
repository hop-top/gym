package cli_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// docCase runs one command in an environment and checks the one document
// it writes to stdout under --format json and --format yaml.
type docCase struct {
	name  string
	setup func(t *testing.T) (e lkEnv, args []string)
	// check receives the parsed document (json numbers float64, yaml ints:
	// compare through str/num helpers).
	check func(t *testing.T, doc any)
	// human is a substring of the output under the default format, which
	// the structured formats must not have changed.
	human string
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("want an object, got %T: %v", v, v)
	}
	return m
}

func asList(t *testing.T, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("want a list, got %T: %v", v, v)
	}
	return l
}

func str(t *testing.T, m map[string]any, k string) string {
	t.Helper()
	v, ok := m[k]
	if !ok {
		t.Fatalf("no key %q in %v", k, m)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("key %q is %T, want string", k, v)
	}
	return s
}

func keysOf(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func wantKeys(t *testing.T, m map[string]any, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := keysOf(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}

// parseDoc parses stdout as the one document of format; any other byte on
// stdout fails the parse.
func parseDoc(t *testing.T, format, out string) any {
	t.Helper()
	var doc any
	var err error
	if format == "json" {
		dec := json.NewDecoder(strings.NewReader(out))
		err = dec.Decode(&doc)
		if err == nil && dec.More() {
			t.Fatalf("stdout holds more than one document:\n%s", out)
		}
	} else {
		err = yaml.Unmarshal([]byte(out), &doc)
	}
	if err != nil {
		t.Fatalf("stdout is not a %s document: %v\n%s", format, err, out)
	}
	return doc
}

func twoSkillEnv(t *testing.T) lkEnv {
	e, _ := lkLocked(t, "")
	return e
}

func readDocCases() []docCase {
	hireManifest := func(t *testing.T, e lkEnv) string {
		writeFiles(t, e.proj, map[string]string{"skills.json": `{"repository":{"name":"acme"},"skills":[]}`})
		return filepath.Join(e.proj, "skills.json")
	}
	return []docCase{
		{"version", func(t *testing.T) (lkEnv, []string) { return newLkEnv(t, ""), []string{"version"} },
			func(t *testing.T, d any) {
				m := asMap(t, d)
				if str(t, m, "name") != "gym" || str(t, m, "version") == "" {
					t.Fatalf("doc = %v", m)
				}
			}, "gym "},
		{"paths", func(t *testing.T) (lkEnv, []string) { return newLkEnv(t, ""), []string{"paths"} },
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "configured", "detected", "known")
				if len(asList(t, m["configured"])) != 0 || len(asList(t, m["detected"])) != 0 {
					t.Fatalf("empty collections must be []: %v", m)
				}
				if len(asList(t, m["known"])) == 0 {
					t.Fatalf("known: %v", m)
				}
			}, "configured install paths: none"},
		{"list", func(t *testing.T) (lkEnv, []string) { return twoSkillEnv(t), []string{"list"} },
			func(t *testing.T, d any) {
				l := asList(t, d)
				if len(l) != 1 {
					t.Fatalf("doc = %v", l)
				}
				m := asMap(t, l[0])
				wantKeys(t, m, "name", "version", "scope", "folder", "depth", "install_path", "source_url")
				if str(t, m, "name") != "lint" || str(t, m, "scope") != "project" {
					t.Fatalf("entry = %v", m)
				}
			}, "NAME  VERSION  SCOPE"},
		{"list empty", func(t *testing.T) (lkEnv, []string) { return newLkEnv(t, ""), []string{"list", "-g"} },
			func(t *testing.T, d any) {
				if l := asList(t, d); len(l) != 0 {
					t.Fatalf("doc = %v", l)
				}
			}, "NAME  VERSION  SCOPE"},
		{"list --check", func(t *testing.T) (lkEnv, []string) { return twoSkillEnv(t), []string{"list", "--check"} },
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "scope", "lock", "ok", "findings")
				if m["ok"] != true || len(asList(t, m["findings"])) != 0 {
					t.Fatalf("doc = %v", m)
				}
			}, "lock ok"},
		{"guard list", func(t *testing.T) (lkEnv, []string) { return newLkEnv(t, ""), []string{"guard", "list"} },
			func(t *testing.T, d any) {
				l := asList(t, d)
				if len(l) == 0 {
					t.Fatal("no policies")
				}
				wantKeys(t, asMap(t, l[0]), "name", "effect", "severity", "source", "message")
			}, "POLICY"},
		{"guard test dir", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			return e, []string{"guard", "test", lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "verdict", "findings", "facts")
				wantKeys(t, asMap(t, m["facts"]), "manifest_present", "digest", "digest_status", "declared_tools",
					"undeclared_tools", "data_class", "max_data_class", "data_class_over", "approval_state", "data_class_escalated")
				if len(asList(t, asMap(t, m["facts"])["declared_tools"])) != 0 {
					t.Fatalf("declared_tools must be []: %v", m)
				}
			}, "verdict:"},
		{"guard test payload", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			writeFiles(t, e.proj, map[string]string{"payload.json": `{"skill":"x"}`})
			return e, []string{"guard", "test", filepath.Join(e.proj, "payload.json")}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "verdict", "findings")
				if len(asList(t, m["findings"])) != 0 {
					t.Fatalf("findings must be [] when none: %v", m)
				}
			}, "verdict:"},
		{"coach list empty", func(t *testing.T) (lkEnv, []string) { return newLkEnv(t, ""), []string{"coach", "list"} },
			func(t *testing.T, d any) {
				if l := asList(t, d); len(l) != 0 {
					t.Fatalf("doc = %v", l)
				}
			}, "user coaches"},
		{"coach list", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			e.mustGym(t, "coach", "hire", hireManifest(t, e), "--name", "acme", "--no-update")
			return e, []string{"coach", "list"}
		},
			func(t *testing.T, d any) {
				l := asList(t, d)
				if len(l) != 1 {
					t.Fatalf("doc = %v", l)
				}
				m := asMap(t, l[0])
				if str(t, m, "name") != "acme" || str(t, m, "scope") != "project" || str(t, m, "url") == "" || str(t, m, "config") == "" {
					t.Fatalf("row = %v", m)
				}
			}, "project coaches"},
	}
}

// runDocCases checks each case: one document in json and in yaml, nothing
// else on stdout, and the human output unchanged under the default format
// and under a human format other than json or yaml.
func runDocCases(t *testing.T, cases []docCase) {
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, format := range []string{"json", "yaml"} {
				e, args := tc.setup(t)
				code, out, errs := e.gym(t, append(args, "--format", format)...)
				if code != 0 {
					t.Fatalf("%s: exit %d\nstdout: %s\nstderr: %s", format, code, out, errs)
				}
				tc.check(t, parseDoc(t, format, out))
			}
			e, args := tc.setup(t)
			code, out, errs := e.gym(t, args...)
			if code != 0 || !strings.Contains(out, tc.human) {
				t.Fatalf("human output changed: exit %d, want %q in:\n%s\n%s", code, tc.human, out, errs)
			}
			e, args = tc.setup(t)
			code, out, errs = e.gym(t, append(args, "--format", "csv")...)
			if code != 0 || !strings.Contains(out, tc.human) {
				t.Fatalf("--format csv changed the output: exit %d, want %q in:\n%s\n%s", code, tc.human, out, errs)
			}
		})
	}
}

// The read commands write one document under --format json and yaml.
func TestFormatReadDocuments(t *testing.T) { runDocCases(t, readDocCases()) }

// The JSON the hand-rolled commands wrote is unchanged: the same keys in
// the same order, two-space indent, one trailing newline.
func TestLegacyJSONBytes(t *testing.T) {
	inOrder := func(t *testing.T, raw string, keys ...string) {
		t.Helper()
		at := 0
		for _, k := range keys {
			i := strings.Index(raw[at:], `"`+k+`":`)
			if i < 0 {
				t.Fatalf("key %q out of order or missing in:\n%s", k, raw)
			}
			at += i + len(k)
		}
	}
	e, _ := lkLocked(t, "")
	_, out, _ := e.gym(t, "list", "--format", "json")
	if !strings.HasPrefix(out, "[\n  {\n    \"name\": \"lint\",") || !strings.HasSuffix(out, "}\n]\n") {
		t.Fatalf("list bytes:\n%s", out)
	}
	inOrder(t, out, "name", "version", "scope", "folder", "depth", "install_path", "source_url")

	_, out, _ = e.gym(t, "list", "--check", "--format", "json")
	if !strings.HasPrefix(out, "{\n  \"scope\": \"project\",") || !strings.HasSuffix(out, "\n}\n") {
		t.Fatalf("list --check bytes:\n%s", out)
	}
	inOrder(t, out, "scope", "lock", "ok", "findings")

	_, out, _ = e.gym(t, "guard", "list", "--format", "json")
	if !strings.HasPrefix(out, "[\n  {\n    \"effect\":") {
		t.Fatalf("guard list bytes:\n%s", out)
	}
	inOrder(t, out, "effect", "message", "name", "severity", "source")

	dir := lkSkillSrc(t, filepath.Join(e.proj, "src9"), "lint", "v9")
	_, out, _ = e.gym(t, "guard", "test", dir, "--format", "json")
	inOrder(t, out, "facts", "approval_state", "data_class", "data_class_escalated", "data_class_over",
		"declared_tools", "digest", "digest_status", "manifest_present", "max_data_class", "undeclared_tools",
		"findings", "rule", "severity", "message", "verdict")
}
