package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"hop.top/gym/internal/registry"
)

// snapshotTree maps every path under roots to a digest of its kind, mode and
// content, so two snapshots differ on any created, removed or rewritten
// file, directory or link.
func snapshotTree(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			h := sha256.New()
			h.Write([]byte(info.Mode().String()))
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				dest, _ := os.Readlink(p)
				h.Write([]byte(dest))
			case info.Mode().IsRegular():
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				h.Write(b)
			}
			out[p] = hex.EncodeToString(h.Sum(nil))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func assertTreeUnchanged(t *testing.T, before, after map[string]string) {
	t.Helper()
	var diffs []string
	for p, h := range after {
		if old, ok := before[p]; !ok {
			diffs = append(diffs, "created "+p)
		} else if old != h {
			diffs = append(diffs, "changed "+p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			diffs = append(diffs, "removed "+p)
		}
	}
	sort.Strings(diffs)
	if len(diffs) > 0 {
		t.Fatalf("dry run changed the disk:\n%s", strings.Join(diffs, "\n"))
	}
}

// planDoc is the document kit's RenderPlan writes under --format json.
type planDoc struct {
	Command string `json:"command"`
	Effects []struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
		Detail string `json:"detail"`
	} `json:"effects"`
	Warnings []string `json:"warnings"`
}

// dryRunCase builds an environment and the dry-run arguments to try there.
type dryRunCase struct {
	name string
	// setup returns the environment, the arguments after the verb prefix
	// and the effects the plan must hold as "kind target-substring".
	setup func(t *testing.T) (e lkEnv, args []string, effects []string)
}

const missingValidator = "validator:\n  command: [gym-test-no-such-validator]\n  timeout_seconds: 5\n"

func dryRunCases() []dryRunCase {
	return []dryRunCase{
		{"learn dir", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			src := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
			return e, []string{"learn", src}, []string{"install skill:lint"}
		}},
		{"learn dir without validator binary", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			// A validator that cannot run fails any real install.
			if err := os.WriteFile(filepath.Join(e.home, ".config", "gym", "config.yaml"), []byte(missingValidator), 0o644); err != nil {
				t.Fatal(err)
			}
			src := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
			if code, _, _ := e.gym(t, "learn", src); code == 0 {
				t.Fatal("precondition: a real install with a missing validator must fail")
			}
			return e, []string{"learn", src}, []string{"install skill:lint"}
		}},
		{"learn registry name", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			src := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
			e.index(t, registry.SkillEntry{Name: "lint", Version: "1.0.0", SourceURL: src})
			return e, []string{"learn", "lint"}, []string{"install skill:lint"}
		}},
		{"learn global", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			cfg := "validator:\n  command: [sh, -c, \"true\"]\n  timeout_seconds: 5\ninstall_paths:\n  - {name: g, path: " + filepath.Join(e.home, "gskills") + ", scope: global}\n"
			if err := os.WriteFile(filepath.Join(e.home, ".config", "gym", "config.yaml"), []byte(cfg), 0o644); err != nil {
				t.Fatal(err)
			}
			src := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
			return e, []string{"learn", "-g", src}, []string{"install skill:lint"}
		}},
		{"learn restore from lock", func(t *testing.T) (lkEnv, []string, []string) {
			e, _ := lkLocked(t, "")
			if err := os.RemoveAll(e.skillDir("lint")); err != nil {
				t.Fatal(err)
			}
			return e, []string{"learn"}, []string{"install skill:lint"}
		}},
		{"train", func(t *testing.T) (lkEnv, []string, []string) {
			e, src := lkLocked(t, "")
			newer := lkSkillSrc(t, filepath.Join(e.proj, "src2"), "lint", "v2")
			e.index(t,
				registry.SkillEntry{Name: "lint", Version: "1.0.0", SourceURL: src},
				registry.SkillEntry{Name: "lint", Version: "1.1.0", SourceURL: newer})
			return e, []string{"train"}, []string{"upgrade skill:lint"}
		}},
		{"unlearn", func(t *testing.T) (lkEnv, []string, []string) {
			e, _ := lkLocked(t, "")
			return e, []string{"unlearn", "lint"}, []string{"remove skill:lint"}
		}},
		{"update", func(t *testing.T) (lkEnv, []string, []string) {
			// The repository is unreachable: a dry update must not try it.
			e := newLkEnv(t, "repositories:\n  - {name: r, url: \"http://127.0.0.1:1/skills.json\"}\n")
			return e, []string{"update"}, []string{"fetch registry:r"}
		}},
		{"coach hire local manifest", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			man := filepath.Join(e.proj, "skills.json")
			writeFiles(t, e.proj, map[string]string{"skills.json": `{"repository":{"name":"acme"},"skills":[]}`})
			return e, []string{"coach", "hire", man}, []string{"add coach:"}
		}},
		{"coach hire remote shorthand", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			return e, []string{"coach", "hire", "acme/skills", "--no-update"}, []string{"add coach:skills"}
		}},
		{"coach dismiss", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			man := filepath.Join(e.proj, "skills.json")
			writeFiles(t, e.proj, map[string]string{"skills.json": `{"repository":{"name":"acme"},"skills":[]}`})
			e.mustGym(t, "coach", "hire", man, "--name", "acme", "--no-update")
			return e, []string{"coach", "dismiss", "acme", "--no-update"}, []string{"remove coach:acme"}
		}},
		{"guard approve", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			dir := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
			return e, []string{"guard", "approve", dir}, []string{"approve skill:lint"}
		}},
		{"guard revoke", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			dir := lkSkillSrc(t, filepath.Join(e.proj, "src"), "lint", "v1")
			e.mustGym(t, "guard", "approve", dir)
			return e, []string{"guard", "revoke", dir}, []string{"revoke skill:lint"}
		}},
		{"paths add", func(t *testing.T) (lkEnv, []string, []string) {
			e := newLkEnv(t, "")
			return e, []string{"paths", "add", "--scope", "global", "--path", filepath.Join(e.home, "extra"), "--name", "extra"}, []string{"add path:extra"}
		}},
	}
}

// A dry run stops after its plan: every write verb that takes --dry-run
// leaves the disk byte-for-byte as it found it, needs no network and no
// validator binary, and says what it would do.
func TestDryRunWritesNothing(t *testing.T) {
	for _, tc := range dryRunCases() {
		t.Run(tc.name, func(t *testing.T) {
			e, args, effects := tc.setup(t)
			roots := []string{e.home, filepath.Dir(e.proj)}
			// Warm the first-run state (keys, dirs) any command creates.
			e.mustGym(t, "paths")
			before := snapshotTree(t, roots...)

			code, out, errs := e.gym(t, append([]string{"--dry-run", "--format", "json"}, args...)...)
			if code != 0 {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errs)
			}
			assertTreeUnchanged(t, before, snapshotTree(t, roots...))

			var doc planDoc
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatalf("stdout is not one plan document: %v\n%s", err, out)
			}
			for _, want := range effects {
				kind, target, _ := strings.Cut(want, " ")
				found := false
				for _, ef := range doc.Effects {
					if ef.Kind == kind && strings.Contains(ef.Target, target) {
						found = true
					}
				}
				if !found {
					t.Fatalf("plan lacks effect %q:\n%s", want, out)
				}
			}
		})
	}
}

// Under the default format `unlearn --dry-run` keeps its "would remove"
// lines; the others print the plan table.
func TestDryRunHumanOutput(t *testing.T) {
	e, _ := lkLocked(t, "")
	other := lkSkillSrc(t, filepath.Join(e.proj, "src2"), "other", "x")
	roots := []string{e.home, filepath.Dir(e.proj)}
	before := snapshotTree(t, roots...)

	code, out, errs := e.gym(t, "unlearn", "--dry-run", "lint")
	if code != 0 || !strings.Contains(out, "would remove lint "+e.skillDir("lint")) {
		t.Fatalf("unlearn: exit %d\n%s\n%s", code, out, errs)
	}
	code, out, errs = e.gym(t, "learn", "--dry-run", other)
	if code != 0 || !strings.Contains(out, "install") || !strings.Contains(out, "skill:other") {
		t.Fatalf("learn: exit %d\n%s\n%s", code, out, errs)
	}
	assertTreeUnchanged(t, before, snapshotTree(t, roots...))
}
