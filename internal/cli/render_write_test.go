package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	"hop.top/gym/internal/registry"
)

func writeDocCases() []docCase {
	hireManifest := func(t *testing.T, e lkEnv) string {
		writeFiles(t, e.proj, map[string]string{"skills.json": `{"repository":{"name":"acme"},"skills":[]}`})
		return filepath.Join(e.proj, "skills.json")
	}
	return []docCase{
		{"learn", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			return e, []string{"learn", lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")}
		},
			func(t *testing.T, d any) {
				l := asList(t, d)
				if len(l) != 1 {
					t.Fatalf("doc = %v", l)
				}
				m := asMap(t, l[0])
				if str(t, m, "name") != "lint" || str(t, m, "action") != "installed" || str(t, m, "scope") != "project" ||
					!strings.HasSuffix(str(t, m, "install_path"), filepath.Join(".gym", "skills", "lint")) || str(t, m, "digest") == "" {
					t.Fatalf("result = %v", m)
				}
			}, "installed lint 0.0.0 ->"},
		{"learn restore nothing", func(t *testing.T) (lkEnv, []string) { e, _ := lkLocked(t, ""); return e, []string{"learn"} },
			func(t *testing.T, d any) {
				if l := asList(t, d); len(l) != 0 {
					t.Fatalf("doc = %v", l)
				}
			}, "nothing to restore"},
		{"train", func(t *testing.T) (lkEnv, []string) {
			e, src := lkLocked(t, "")
			newer := lkSkillSrc(t, filepath.Join(e.proj, "src2"), "lint", "v2")
			e.index(t,
				registry.SkillEntry{Name: "lint", Version: "1.0.0", SourceURL: src},
				registry.SkillEntry{Name: "lint", Version: "1.1.0", SourceURL: newer})
			return e, []string{"train"}
		},
			func(t *testing.T, d any) {
				l := asList(t, d)
				if len(l) != 1 {
					t.Fatalf("doc = %v", l)
				}
				m := asMap(t, l[0])
				if str(t, m, "name") != "lint" || str(t, m, "action") != "upgraded" || str(t, m, "from") != "1.0.0" || str(t, m, "version") != "1.1.0" {
					t.Fatalf("result = %v", m)
				}
			}, "upgraded lint (project): 1.0.0 -> 1.1.0"},
		{"train nothing", func(t *testing.T) (lkEnv, []string) { e, _ := lkLocked(t, ""); return e, []string{"train"} },
			func(t *testing.T, d any) {
				if l := asList(t, d); len(l) != 0 {
					t.Fatalf("doc = %v", l)
				}
			}, "no upgrades available"},
		{"unlearn", func(t *testing.T) (lkEnv, []string) { e, _ := lkLocked(t, ""); return e, []string{"unlearn", "lint"} },
			func(t *testing.T, d any) {
				l := asList(t, d)
				if len(l) != 1 {
					t.Fatalf("doc = %v", l)
				}
				m := asMap(t, l[0])
				if str(t, m, "name") != "lint" || str(t, m, "action") != "removed" {
					t.Fatalf("result = %v", m)
				}
			}, "removed lint "},
		{"update", func(t *testing.T) (lkEnv, []string) { return newLkEnv(t, ""), []string{"update"} },
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "action", "skills", "new_skills", "upgrades")
				if str(t, m, "action") != "updated" || len(asList(t, m["new_skills"])) != 0 || len(asList(t, m["upgrades"])) != 0 {
					t.Fatalf("doc = %v", m)
				}
			}, "updated registry: 0 skills"},
		{"coach hire", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			return e, []string{"coach", "hire", hireManifest(t, e), "--name", "acme", "--no-update"}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "name", "url", "curated", "scope", "config", "action")
				if str(t, m, "name") != "acme" || str(t, m, "action") != "hired" || str(t, m, "scope") != "project" {
					t.Fatalf("doc = %v", m)
				}
			}, `hired coach "acme"`},
		{"coach dismiss", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			e.mustGym(t, "coach", "hire", hireManifest(t, e), "--name", "acme", "--no-update")
			return e, []string{"coach", "dismiss", "acme", "--no-update"}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "name", "scope", "config", "removed", "action")
				if str(t, m, "name") != "acme" || str(t, m, "action") != "dismissed" {
					t.Fatalf("doc = %v", m)
				}
			}, "dismissed 1 coach(es)"},
		{"coach dismiss no match", func(t *testing.T) (lkEnv, []string) {
			return newLkEnv(t, ""), []string{"coach", "dismiss", "nobody", "--no-update"}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				if str(t, m, "action") != "unchanged" {
					t.Fatalf("doc = %v", m)
				}
			}, `no coaches matched "nobody"`},
		{"guard approve", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			return e, []string{"guard", "approve", lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				if str(t, m, "skill") != "lint" || str(t, m, "state") != "approved" || str(t, m, "action") != "approved" ||
					!strings.HasPrefix(str(t, m, "digest"), "sha256:") || str(t, m, "by") == "" || str(t, m, "at") == "" {
					t.Fatalf("doc = %v", m)
				}
			}, "approved lint sha256:"},
		{"guard revoke", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			return e, []string{"guard", "revoke", "lint"}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				if str(t, m, "skill") != "lint" || str(t, m, "state") != "revoked" || str(t, m, "action") != "revoked" {
					t.Fatalf("doc = %v", m)
				}
			}, "revoked lint (all digests)"},
		{"paths add", func(t *testing.T) (lkEnv, []string) {
			e := newLkEnv(t, "")
			return e, []string{"paths", "add", "--scope", "global", "--path", filepath.Join(e.home, "extra"), "--name", "extra"}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "name", "scope", "path", "config", "action")
				if str(t, m, "name") != "extra" || str(t, m, "action") != "added" || str(t, m, "scope") != "global" {
					t.Fatalf("doc = %v", m)
				}
			}, "added install path extra [global]"},
		{"paths add choices", func(t *testing.T) (lkEnv, []string) {
			return newLkEnv(t, ""), []string{"paths", "add", "--scope", "global"}
		},
			func(t *testing.T, d any) {
				m := asMap(t, d)
				wantKeys(t, m, "choices")
				if len(asList(t, m["choices"])) == 0 {
					t.Fatalf("doc = %v", m)
				}
			}, "choose one of these"},
	}
}

// The write verbs write one document under --format json and yaml.
func TestFormatWriteDocuments(t *testing.T) { runDocCases(t, writeDocCases()) }

// A structured run keeps progress and notes off stdout: they go to stderr.
func TestFormatWriteVerbProseOnStderr(t *testing.T) {
	e := newLkEnv(t, "")
	src := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
	code, out, errs := e.gym(t, "learn", src, "--format", "json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if strings.Contains(out, "installed lint") {
		t.Fatalf("prose on stdout:\n%s", out)
	}
	if !strings.Contains(errs, "installed lint") {
		t.Fatalf("prose not on stderr:\n%s", errs)
	}
}
