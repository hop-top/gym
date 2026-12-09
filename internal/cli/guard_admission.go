package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"hop.top/gym/internal/approvals"
	"hop.top/gym/internal/config"
	"hop.top/gym/internal/events"
	"hop.top/gym/internal/guard"
	"hop.top/gym/internal/install"
	"hop.top/gym/internal/lock"
	"hop.top/gym/internal/registry"
)

// skillDirTarget reports whether target selects admission mode: a
// directory, or a SKILL.md file (its directory is the skill root). Any
// other file is a raw JSON payload.
func skillDirTarget(target string) (string, bool) {
	st, err := os.Stat(target)
	if err != nil {
		return "", false
	}
	if st.IsDir() {
		return target, true
	}
	if filepath.Base(target) == "SKILL.md" {
		return filepath.Dir(target), true
	}
	return "", false
}

// skillDirOptions simulate operator state for a dry run.
type skillDirOptions struct {
	ApprovalState string
	ExpectDigest  string
}

// skillDirResult is the outcome of the shared admission + policy
// evaluation for one skill directory.
type skillDirResult struct {
	Verdict  guard.Verdict
	Findings []guard.Finding
	Facts    install.AdmissionResult
	// Hard is the admission rejection reason when a hard integrity
	// check failed (policies are not evaluated then).
	Hard string
}

// evaluateSkillDir runs the same admission function and policy engine
// the install path uses, read-only: nothing is copied or installed.
// Install-time inputs that depend on a destination (paths) are absent.
func (a *App) evaluateSkillDir(dir string, opts skillDirOptions) (skillDirResult, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return skillDirResult{}, err
	}
	cfg, err := config.LoadMergedConfig(a.CWD, a.cfgPaths, a.cfgOverrides)
	if err != nil {
		return skillDirResult{}, err
	}
	a.applyAdmissionFlags(&cfg)
	if opts.ExpectDigest != "" && !install.ValidDigest(opts.ExpectDigest) {
		return skillDirResult{}, fmt.Errorf("invalid --expect-digest %q (want sha256:<64 lowercase hex>)", opts.ExpectDigest)
	}
	if opts.ApprovalState != "" && !approvals.ValidState(opts.ApprovalState) {
		return skillDirResult{}, fmt.Errorf("invalid --approval-state %q (one of: unreviewed, approved, revoked)", opts.ApprovalState)
	}

	entry := registry.SkillEntry{Name: filepath.Base(abs), SourceURL: abs, Version: "0.0.0"}
	adm, err := install.Admit(install.AdmissionInput{
		SkillPath:     abs,
		Entry:         entry,
		Admission:     cfg.Admission,
		SourceKind:    lock.KindDir,
		ApprovalState: opts.ApprovalState,
		ExpectDigest:  opts.ExpectDigest,
	})
	var ae *install.AdmissionError
	if errors.As(err, &ae) {
		return skillDirResult{
			Verdict:  guard.VerdictDeny,
			Findings: []guard.Finding{{Rule: ae.Reason, Severity: string(guard.SeverityDeny), Message: ae.Detail}},
			Facts:    adm,
			Hard:     ae.Reason,
		}, nil
	}
	if err != nil {
		return skillDirResult{}, err
	}

	eng, err := a.loadGuardEngine()
	if err != nil {
		return skillDirResult{}, err
	}
	scan := install.ScanStaging(abs)
	payload := withAdmission(events.SkillInstallRequestedPayload{
		Skill:              entry.Name,
		Version:            entry.Version,
		SourceURL:          install.RedactURL(entry.SourceURL),
		Scope:              "project",
		Postinstall:        scan.Postinstall,
		ShellHook:          scan.ShellHook,
		Scan:               scan.Scan,
		Scripts:            scan.Scripts,
		LargestBinaryBytes: scan.LargestBinaryBytes,
	}, adm)
	verdict, findings := eng.Evaluate(guard.InstallActivation(payload))
	return skillDirResult{Verdict: verdict, Findings: findings, Facts: adm}, nil
}

func (a *App) runGuardTestDir(cmd *cobra.Command, dir string) error {
	opts := skillDirOptions{}
	if cmd != nil {
		opts.ApprovalState, _ = cmd.Flags().GetString("approval-state")
		opts.ExpectDigest, _ = cmd.Flags().GetString("expect-digest")
	}
	res, err := a.evaluateSkillDir(dir, opts)
	if err != nil {
		return err
	}
	facts := res.Facts
	if a.docFormat() != "" {
		findings := res.Findings
		if findings == nil {
			findings = []guard.Finding{}
		}
		_ = a.emitDoc(guardSkillDoc{
			Facts: guardFactsDoc{
				ApprovalState: facts.ApprovalState, DataClass: facts.DataClass,
				DataClassEscalated: facts.DataClassEscalated, DataClassOver: facts.DataClassOver,
				DeclaredTools: orEmpty(facts.DeclaredTools), Digest: facts.Digest,
				DigestStatus: facts.DigestStatus, ManifestPresent: facts.ManifestPresent,
				MaxDataClass: facts.MaxDataClass, UndeclaredTools: orEmpty(facts.UndeclaredTools),
			},
			Findings: findings,
			Verdict:  string(res.Verdict),
		})
	} else {
		fmt.Fprintf(a.Stdout, "verdict: %s\n", res.Verdict)
		if len(res.Findings) == 0 {
			fmt.Fprintln(a.Stdout, "no findings")
		}
		for _, f := range res.Findings {
			fmt.Fprintf(a.Stdout, "  %s [%s] %s\n", f.Rule, f.Severity, f.Message)
		}
		fmt.Fprintf(a.Stdout, "digest: %s (%s)\n", orDash(facts.Digest), orDash(facts.DigestStatus))
		fmt.Fprintf(a.Stdout, "manifest: %v\n", facts.ManifestPresent)
		fmt.Fprintf(a.Stdout, "declared_tools: %s\n", orDash(strings.Join(facts.DeclaredTools, " ")))
		fmt.Fprintf(a.Stdout, "undeclared_tools: %s\n", orDash(strings.Join(facts.UndeclaredTools, " ")))
		fmt.Fprintf(a.Stdout, "data_class: %s (ceiling %s)\n", orDash(facts.DataClass), orDash(facts.MaxDataClass))
		fmt.Fprintf(a.Stdout, "approval_state: %s\n", orDash(facts.ApprovalState))
	}
	if res.Verdict == guard.VerdictDeny {
		return fmt.Errorf("policy deny")
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// orEmpty is s, or an empty list for nil, so a document holds [] not null.
func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// guardFactsDoc is the admission facts of `guard test <dir>`. The fields
// are in the order the JSON keys have always been written.
type guardFactsDoc struct {
	ApprovalState      string   `json:"approval_state" yaml:"approval_state"`
	DataClass          string   `json:"data_class" yaml:"data_class"`
	DataClassEscalated bool     `json:"data_class_escalated" yaml:"data_class_escalated"`
	DataClassOver      bool     `json:"data_class_over" yaml:"data_class_over"`
	DeclaredTools      []string `json:"declared_tools" yaml:"declared_tools"`
	Digest             string   `json:"digest" yaml:"digest"`
	DigestStatus       string   `json:"digest_status" yaml:"digest_status"`
	ManifestPresent    bool     `json:"manifest_present" yaml:"manifest_present"`
	MaxDataClass       string   `json:"max_data_class" yaml:"max_data_class"`
	UndeclaredTools    []string `json:"undeclared_tools" yaml:"undeclared_tools"`
}

// guardSkillDoc is `guard test <dir>` as a document.
type guardSkillDoc struct {
	Facts    guardFactsDoc   `json:"facts" yaml:"facts"`
	Findings []guard.Finding `json:"findings" yaml:"findings"`
	Verdict  string          `json:"verdict" yaml:"verdict"`
}
