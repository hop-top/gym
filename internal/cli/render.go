package cli

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"hop.top/gym/internal/state"
)

// runCtx is what the running command hands to the renderer: the command
// (for its --format, --cols, --output flags) and kit's viper.
type runCtx struct {
	cmd *cobra.Command
	v   *viper.Viper
}

// docFormat is the document format the running command asked for:
// output.JSON or output.YAML, "" for a human format. Human formats keep the
// prose and tables of each command.
func (a *App) docFormat() string {
	if a.run.cmd == nil {
		return ""
	}
	f, _ := a.run.cmd.Flags().GetString("format")
	switch strings.ToLower(f) {
	case "json":
		return output.JSON
	case "yaml":
		return output.YAML
	}
	return ""
}

// emitDoc writes doc, the one document of the run, through kit's renderer
// (--format, --cols, --output and --template apply).
func (a *App) emitDoc(doc any) error {
	return output.Dispatch(a.run.cmd, a.run.v, doc)
}

// docSink collects the result of a write verb while it runs.
type docSink struct {
	skills []skillResult
	obj    any
}

// record adds one affected skill to the run's result.
func (a *App) record(r skillResult) {
	if a.sink != nil {
		a.sink.skills = append(a.sink.skills, r)
	}
}

// setDoc sets the run's single-entity result; the first one set wins, so a
// verb that ends by running another (hire, then update) keeps its own.
func (a *App) setDoc(doc any) {
	if a.sink != nil && a.sink.obj == nil {
		a.sink.obj = doc
	}
}

// withDoc runs a write verb. Under a structured --format its prose goes to
// stderr and stdout holds one document: the entity set with setDoc, or,
// for a verb on skills (list true), the skills recorded, [] when none. A
// failed run still writes what it did before failing. A dry run renders
// its own plan.
func (a *App) withDoc(cmd *cobra.Command, list bool, run func() error) error {
	if a.docFormat() == "" || kitcli.IsDryRun(cmd) {
		return run()
	}
	a.sink = &docSink{}
	stdout := a.Stdout
	a.Stdout = a.Stderr
	err := run()
	a.Stdout = stdout
	sink := a.sink
	a.sink = nil
	var doc any
	switch {
	case sink.obj != nil:
		doc = sink.obj
	case list:
		doc = sink.skills
		if sink.skills == nil {
			doc = []skillResult{}
		}
	default:
		return err
	}
	if err != nil && sink.obj == nil && len(sink.skills) == 0 {
		return err
	}
	if derr := a.emitDoc(doc); derr != nil && err == nil {
		return derr
	}
	return err
}

// skillResult is one skill a write verb affected, in the field names of
// its list sibling (listEntry) plus what was done.
type skillResult struct {
	Name        string `json:"name" yaml:"name" table:"name"`
	Version     string `json:"version" yaml:"version" table:"version"`
	Scope       string `json:"scope" yaml:"scope" table:"scope"`
	Folder      string `json:"folder,omitempty" yaml:"folder,omitempty" table:"folder"`
	Depth       int    `json:"depth" yaml:"depth" table:"depth"`
	InstallPath string `json:"install_path" yaml:"install_path" table:"install_path"`
	SourceURL   string `json:"source_url,omitempty" yaml:"source_url,omitempty" table:"source_url"`
	Digest      string `json:"digest,omitempty" yaml:"digest,omitempty" table:"digest"`
	// Action is installed, upgraded or removed.
	Action string `json:"action" yaml:"action" table:"action"`
	// From is the version an upgrade replaced.
	From string `json:"from,omitempty" yaml:"from,omitempty" table:"from"`
}

// newSkillResult describes rec, an install record of scope rooted at root
// ("" for global), after action.
func newSkillResult(rec state.InstalledSkill, scope, root, action string) skillResult {
	if scope == "global" {
		root = ""
	}
	return skillResult{
		Name: rec.Name, Version: rec.Version, Scope: scope, Folder: root,
		InstallPath: rec.InstallPath, SourceURL: rec.SourceURL, Digest: rec.Digest, Action: action,
	}
}
