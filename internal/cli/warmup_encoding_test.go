package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hop.top/gym/internal/cli"
)

// warmupGolden holds the artifact bytes each encoding produced before the
// local flag was renamed; @HOME@ stands for the test home directory.
var warmupGolden = map[string]string{
	"xml":       "<available_skills>\n  <skill>\n    <name>alpha</name>\n    <description>Alpha &lt;&amp;&gt; skill</description>\n    <location>global</location>\n  </skill>\n</available_skills>\n",
	"json":      "[\n  {\n    \"name\": \"alpha\",\n    \"description\": \"Alpha \\u003c\\u0026\\u003e skill\",\n    \"version\": \"1.2.3\",\n    \"scope\": \"global\",\n    \"install_path\": \"@HOME@/.claude/skills/alpha\",\n    \"depth\": 0\n  }\n]\n",
	"agents-md": "# Available Skills\n\nSkills available for use by agents. Use `/skill <name>` to load a skill on-demand.\n\n## Global Skills\n\n- **alpha**: Alpha <&> skill\n\n",
}

func warmupGoldenHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	stateDir := filepath.Join(home, ".local", "state", "gym")
	sd := filepath.Join(home, ".claude", "skills", "alpha")
	for _, d := range []string{stateDir, sd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFiles(t, sd, map[string]string{"SKILL.md": "---\nname: alpha\ndescription: Alpha <&> skill\n---\nBody\n"})
	writeFiles(t, stateDir, map[string]string{"installed-global.json": `{"skills":[{"name":"alpha","version":"1.2.3","source_url":"https://example.com/alpha","installed_at":"2024-02-10T12:00:00Z","install_path":"` + sd + `"}]}`})
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("HOME", home)
	return home
}

func warmupRun(t *testing.T, home string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	app := cli.NewApp(&out, &errb, home)
	code := app.Run(append([]string{"warmup", "--scope", "global"}, args...))
	return code, strings.ReplaceAll(out.String(), home, "@HOME@"), errb.String()
}

// --encoding selects the artifact; each value yields the bytes the local
// --format flag yielded before the rename.
func TestWarmupEncodingBytes(t *testing.T) {
	home := warmupGoldenHome(t)
	for enc, want := range warmupGolden {
		code, out, errs := warmupRun(t, home, "--encoding", enc)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", enc, code, errs)
		}
		if out != want {
			t.Errorf("%s: bytes differ\n got: %q\nwant: %q", enc, out, want)
		}
	}
}

func TestWarmupEncodingDefaultIsXML(t *testing.T) {
	home := warmupGoldenHome(t)
	code, out, errs := warmupRun(t, home)
	if code != 0 || out != warmupGolden["xml"] {
		t.Errorf("default: exit %d, out %q, err %q", code, out, errs)
	}
}

// --format keeps its global meaning: it does not select the encoding, and
// the artifact reaches stdout unwrapped under any global format.
func TestWarmupFormatIsNotEncoding(t *testing.T) {
	home := warmupGoldenHome(t)
	for _, f := range []string{"xml", "agents-md"} {
		code, out, errs := warmupRun(t, home, "--format", f)
		if code != 0 {
			t.Fatalf("--format %s: exit %d: %s", f, code, errs)
		}
		if out != warmupGolden["xml"] {
			t.Errorf("--format %s selected the encoding: %q", f, out)
		}
	}
	for _, f := range []string{"json", "yaml"} {
		code, out, errs := warmupRun(t, home, "--format", f, "--encoding", "agents-md")
		if code != 0 {
			t.Fatalf("--format %s: exit %d: %s", f, code, errs)
		}
		if out != warmupGolden["agents-md"] {
			t.Errorf("--format %s altered the artifact: %q", f, out)
		}
	}
}

func TestWarmupRejectsUnknownEncoding(t *testing.T) {
	home := warmupGoldenHome(t)
	code, out, _ := warmupRun(t, home, "--encoding", "toml")
	if code == 0 || out != "" {
		t.Errorf("unknown encoding: exit %d, out %q", code, out)
	}
}
