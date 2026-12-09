package cli

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"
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
