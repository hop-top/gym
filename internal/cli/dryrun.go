package cli

import (
	"strings"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

// dryRun collects what a write verb would do under --dry-run and renders
// it once, as kit's plan, in the active --format. It is nil outside a dry
// run, so a verb branches on `d != nil` and every method is nil-safe.
//
// A dry run reads local state and decides; it never fetches, runs the
// validator, publishes an install event, takes a gate or writes a file.
type dryRun struct {
	cmd      *cobra.Command
	effects  []kitcli.Effect
	warnings []string
}

// newDryRun is the collector of cmd's run, or nil when cmd is not under
// --dry-run.
func newDryRun(cmd *cobra.Command) *dryRun {
	if cmd == nil || !kitcli.IsDryRun(cmd) {
		return nil
	}
	return &dryRun{cmd: cmd}
}

// structuredFormat reports whether cmd's --format is a document format
// (json or yaml) rather than a human one.
func structuredFormat(cmd *cobra.Command) bool {
	f, _ := cmd.Flags().GetString("format")
	switch strings.ToLower(f) {
	case "json", "yaml":
		return true
	}
	return false
}

// add records one effect.
func (d *dryRun) add(kind, target, detail string, reversible bool) {
	if d == nil {
		return
	}
	d.effects = append(d.effects, kitcli.Effect{Kind: kind, Target: target, Detail: detail, Reversible: reversible})
}

// warn records an advisory about the plan.
func (d *dryRun) warn(msg string) {
	if d == nil {
		return
	}
	d.warnings = append(d.warnings, msg)
}

// render writes the plan.
func (d *dryRun) render() error {
	return kitcli.RenderPlan(d.cmd, kitcli.Plan{Effects: d.effects, Warnings: d.warnings})
}
