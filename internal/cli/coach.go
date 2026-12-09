package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"
	"hop.top/kit/go/console/progress"

	"hop.top/gym/internal/config"
	"hop.top/gym/internal/eventbus"
	"hop.top/gym/internal/events"
	"hop.top/gym/internal/judge"
	"hop.top/gym/internal/registry"
)

// coachHireOptions bundles the runtime knobs runCoachHire needs.
// Owned by cobra.go's RunE which reads cmd.Flags() and passes a fully
// populated value down. Plumbed as a struct (rather than a long arg
// list) so future flags don't churn every callsite.
type coachHireOptions struct {
	Global      bool
	Name        string
	Curated     bool
	NoUpdate    bool
	Force       bool
	GateTimeout time.Duration
	Insecure    bool
	// Dry is the plan of a --dry-run; nil for a real run.
	Dry *dryRun
}

type manifestInfo struct {
	Name string
}

// tryFetchManifestInfo loads the manifest at loc through the loader gym
// update uses: a path or file:// URL is read from disk, an http(s) URL goes
// through the network policy.
func tryFetchManifestInfo(ctx context.Context, loc string) (manifestInfo, error) {
	rep := progress.FromContext(ctx)
	rep.Emit(ctx, progress.Event{
		Phase: "fetch-manifest",
		Item:  loc,
		At:    time.Now().UTC(),
	})
	fail := func(err error) (manifestInfo, error) {
		emitFetchManifestDone(ctx, rep, loc, false)
		return manifestInfo{}, err
	}
	// A decode problem names a local file; a fetch error already does.
	invalid := func(err error) (manifestInfo, error) {
		if p, ok := registry.LocalIndexPath(loc); ok {
			err = fmt.Errorf("manifest %s: %w", p, err)
		}
		return fail(err)
	}
	b, err := registry.HTTPFetcher{Client: &http.Client{Timeout: 10 * time.Second}}.Fetch(ctx, loc)
	if err != nil {
		return fail(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return invalid(err)
	}
	if _, ok := raw["skills"]; !ok {
		return invalid(errors.New("missing skills key"))
	}
	var repo struct {
		Repository struct {
			Name string `json:"name"`
		} `json:"repository"`
	}
	if b, ok := raw["repository"]; ok {
		_ = json.Unmarshal(b, &repo.Repository)
	}
	emitFetchManifestDone(ctx, rep, loc, true)
	return manifestInfo{Name: strings.TrimSpace(repo.Repository.Name)}, nil
}

// emitFetchManifestDone is the local "phase ended" helper for the
// coach manifest pre-validate path. Mirrors the kit/console/progress
// contract that completion is signalled by an OK pointer.
func emitFetchManifestDone(ctx context.Context, r progress.Reporter, item string, ok bool) {
	flag := ok
	r.Emit(ctx, progress.Event{
		Phase: "fetch-manifest",
		Item:  item,
		OK:    &flag,
		At:    time.Now().UTC(),
	})
}

func isRepoShorthand(s string) bool {
	if strings.Contains(s, "://") {
		return false
	}
	if strings.HasPrefix(s, "git@") || strings.HasPrefix(s, "ssh://") {
		return false
	}
	if strings.Count(s, "/") != 1 {
		return false
	}
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "/") {
		return false
	}
	parts := strings.Split(s, "/")
	return parts[0] != "" && parts[1] != ""
}

func ghRawCandidates(owner, repo string) []string {
	return []string{
		"https://raw.githubusercontent.com/" + owner + "/" + repo + "/main/skills.json",
		"https://raw.githubusercontent.com/" + owner + "/" + repo + "/master/skills.json",
	}
}

// looksLikePath reports whether ref is written as a path: absolute, ./, ../
// or ~-prefixed.
func looksLikePath(ref string) bool {
	if filepath.IsAbs(ref) || strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "~") {
		return true
	}
	for _, p := range []string{"./", "../", "." + string(filepath.Separator), ".." + string(filepath.Separator)} {
		if strings.HasPrefix(ref, p) {
			return true
		}
	}
	return false
}

// resolveLocalManifest maps a hire argument naming a local index file to
// the location stored in config, resolvable from any working directory.
// A file:// URL must hold an absolute path and is kept as given; a path
// (absolute, relative to cwd or ~-prefixed) becomes absolute. ok is false
// when ref is not local: a URL, or neither path-looking nor an existing
// regular file (owner/repo keeps its shorthand meaning).
func resolveLocalManifest(ref, cwd string) (loc string, ok bool, err error) {
	if p, isFile := strings.CutPrefix(ref, "file://"); isFile {
		if !filepath.IsAbs(filepath.FromSlash(p)) {
			return "", true, fmt.Errorf("file URL %s: want an absolute path (file:///path/to/skills.json)", ref)
		}
		return ref, true, nil
	}
	if strings.Contains(ref, "://") {
		return "", false, nil
	}
	p := ref
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~"+string(filepath.Separator)) {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", true, fmt.Errorf("manifest path %s: %w", ref, herr)
		}
		p = filepath.Join(home, p[1:])
	} else if strings.HasPrefix(p, "~") {
		return "", true, fmt.Errorf("manifest path %s: only ~/ is expanded", ref)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	p = filepath.Clean(p)
	if looksLikePath(ref) {
		return p, true, nil
	}
	if fi, serr := os.Stat(p); serr == nil && fi.Mode().IsRegular() {
		return p, true, nil
	}
	return "", false, nil
}

func manifestCandidates(ref string) ([]string, error) {
	if isRepoShorthand(ref) {
		parts := strings.Split(ref, "/")
		return ghRawCandidates(parts[0], parts[1]), nil
	}
	if strings.Contains(ref, "://") {
		u, err := url.Parse(ref)
		if err != nil {
			return nil, err
		}
		switch u.Host {
		case "github.com":
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) >= 2 {
				repo := strings.TrimSuffix(parts[1], ".git")
				return ghRawCandidates(parts[0], repo), nil
			}
		}
		if strings.HasSuffix(u.Path, "/") {
			u.Path = path.Join(u.Path, "skills.json")
			return []string{u.String()}, nil
		}
		if strings.HasSuffix(u.Path, ".json") {
			return []string{ref}, nil
		}
		return nil, fmt.Errorf("expected a manifest URL ending in .json or a repo shorthand owner/repo")
	}
	return nil, fmt.Errorf("expected manifest URL or repo shorthand owner/repo")
}

func deriveSourceName(urlOrRef string) string {
	if !strings.Contains(urlOrRef, "://") && filepath.IsAbs(urlOrRef) {
		if b := strings.TrimSuffix(filepath.Base(urlOrRef), ".json"); b != "" && b != "." && b != string(filepath.Separator) {
			return b
		}
		return "source"
	}
	if isRepoShorthand(urlOrRef) {
		parts := strings.Split(urlOrRef, "/")
		return parts[1]
	}
	if strings.Contains(urlOrRef, "://") {
		u, err := url.Parse(urlOrRef)
		if err == nil {
			b := path.Base(u.Path)
			b = strings.TrimSuffix(b, ".json")
			if b != "" && b != "." && b != "/" {
				return b
			}
		}
	}
	return "source"
}

func (a *App) runCoachHire(ctx context.Context, opts coachHireOptions, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return errors.New("coach hire requires exactly one manifest url, path or owner/repo")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	emitPhase(ctx, "resolve", ref)
	local, isLocal, err := resolveLocalManifest(ref, a.CWD)
	if err != nil {
		emitFail(ctx, "resolve", ref)
		return err
	}
	var cands []string
	if isLocal {
		cands = []string{local}
	} else if cands, err = manifestCandidates(ref); err != nil {
		emitFail(ctx, "resolve", ref)
		return err
	}
	if opts.Dry != nil {
		return a.planCoachHire(opts, ref, local, isLocal, cands)
	}

	selected := ""
	info := manifestInfo{}
	fetchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var lastErr error
	for _, c := range cands {
		emitPhase(ctx, "fetch", c)
		mi, err := tryFetchManifestInfo(fetchCtx, c)
		if err == nil {
			emitOK(ctx, "fetch", c)
			selected = c
			info = mi
			break
		}
		emitFail(ctx, "fetch", c)
		lastErr = err
	}
	if selected == "" {
		if !opts.Force {
			return fmt.Errorf("could not fetch/validate manifest (last error: %v); pass an explicit skills.json URL or use --force", lastErr)
		}
		selected = cands[0]
	}
	coachName := strings.TrimSpace(opts.Name)
	if coachName == "" {
		if info.Name != "" {
			coachName = info.Name
		} else {
			nameFrom := ref
			if isLocal {
				nameFrom = local
			}
			coachName = deriveSourceName(nameFrom)
		}
	}

	target := "project"
	if opts.Global {
		target = "user"
	}

	// Sync gate: ask the bus for a coach judgement (rsx-backed) and
	// honor the verdict per --strict / --insecure semantics. Refer to
	// internal/judge for the publisher contract.
	if err := a.gateCoachHire(ctx, opts, ref, selected); err != nil {
		return err
	}

	emitPhase(ctx, "save", coachName)
	cfgPath, err := config.AddRepository(a.CWD, target, config.RepositoryConfig{Name: coachName, URL: selected, Curated: opts.Curated})
	if err != nil {
		emitFail(ctx, "save", coachName)
		return err
	}
	emitOK(ctx, "save", coachName)
	scopeName := "project"
	if opts.Global {
		scopeName = "user"
	}
	a.setDoc(coachResult{Name: coachName, URL: selected, Curated: opts.Curated, Scope: scopeName, Config: cfgPath, Action: "hired"})
	a.printlnf("hired coach %q -> %s", coachName, selected)
	a.printlnf("updated config: %s", cfgPath)
	if opts.NoUpdate {
		return nil
	}
	return a.runUpdateCtx(ctx)
}

// planCoachHire is `coach hire --dry-run`. A manifest on disk is read, as
// a real run would; a remote one is not fetched, so its name and the URL
// that answers are the plan's best reading and a warning says so. The
// judgement gate is not taken.
func (a *App) planCoachHire(opts coachHireOptions, ref, local string, isLocal bool, cands []string) error {
	d := opts.Dry
	selected := cands[0]
	info := manifestInfo{}
	if isLocal {
		mi, err := tryFetchManifestInfo(context.Background(), local)
		switch {
		case err == nil:
			info = mi
		case !opts.Force:
			return fmt.Errorf("could not read/validate manifest (last error: %v); use --force", err)
		}
	} else {
		d.warn("remote manifest not fetched: the coach name and the URL that answers are settled when run")
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = info.Name
	}
	if name == "" {
		nameFrom := ref
		if isLocal {
			nameFrom = local
		}
		name = deriveSourceName(nameFrom)
	}
	target := "project"
	if opts.Global {
		target = "user"
	}
	cfgPath, err := config.ConfigPathFor(a.CWD, target)
	if err != nil {
		return err
	}
	d.add("add", "coach:"+name, fmt.Sprintf("%s in %s", selected, cfgPath), true)
	if !opts.NoUpdate {
		d.add("write", "registry-index", "gym update after hiring", true)
	}
	return d.render()
}

// gateCoachHire publishes gym.coach.repository.hire_requested and
// blocks awaiting gym.coach.judgement.completed. Behavior:
//
//   - timeout (no reply): fail-open with a WARN log by default;
//     fail-closed when --strict is set.
//   - verdict=allow: silent.
//   - verdict=warn: print findings, proceed.
//   - verdict=deny: print findings, error out — unless --insecure
//     lowers it to WARN.
//
// Bus is nil-safe: if the App has no bus (legacy callers, unit tests
// that bypass PersistentPreRunE) the gate is a no-op.
func (a *App) gateCoachHire(ctx context.Context, opts coachHireOptions, ref, manifestURL string) error {
	if a == nil || a.bus == nil {
		return nil
	}
	scope := "project"
	if opts.Global {
		scope = "global"
	}
	repoForJudge := ref
	// Prefer the canonicalised URL we resolved (the one that landed in
	// the manifest) so the cache key matches across `coach hire ref`
	// vs subsequent `coach list` lookups.
	if manifestURL != "" {
		repoForJudge = manifestURL
	}

	timeout := opts.GateTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	emitPhase(ctx, "judge", ref)
	resp, err := a.bus.RequestResponse(ctx,
		events.TopicCoachHireRequested,
		string(events.TopicCoachJudgementCompleted),
		events.CoachHireRequestedPayload{
			Repo: repoForJudge, Scope: scope, Curated: opts.Curated,
		},
		timeout,
	)
	if err != nil {
		emitFail(ctx, "judge", ref)
		if errors.Is(err, eventbus.ErrTimeout) {
			if eventbus.IsStrict(viper.GetViper()) {
				return fmt.Errorf("coach judgement timed out after %s (strict mode)", timeout)
			}
			a.Logger().Warnf("coach judgement timed out after %s; proceeding (use --strict to fail closed)", timeout)
			return nil
		}
		// Bus-level error (publisher gone, transport error). Fail-open
		// matches the rsx subprocess failure mode: warn and proceed.
		a.Logger().Warnf("coach judgement bus error: %v; proceeding", err)
		return nil
	}
	emitOK(ctx, "judge", ref)

	var verdict events.CoachJudgementCompletedPayload
	if derr := resp.Decode(&verdict); derr != nil {
		a.Logger().Warnf("decode judgement: %v; proceeding", derr)
		return nil
	}

	switch strings.ToLower(verdict.Verdict) {
	case "allow", "":
		if verdict.Score > 0 {
			a.Logger().Infof("coach %s allowed (score %d/100)", ref, verdict.Score)
		}
		return nil
	case "warn":
		a.Logger().Warnf("coach %s flagged (score %d/100)", ref, verdict.Score)
		printFindings(a, verdict.Findings)
		return nil
	case "deny":
		printFindings(a, verdict.Findings)
		if opts.Insecure {
			a.Logger().Warnf("coach %s denied (score %d/100); --insecure lowers to WARN, proceeding", ref, verdict.Score)
			return nil
		}
		return fmt.Errorf("coach %s denied by judgement (score %d/100); pass --insecure to override", ref, verdict.Score)
	default:
		a.Logger().Warnf("unknown verdict %q for %s; proceeding", verdict.Verdict, ref)
		return nil
	}
}

// printFindings is a small helper so the coach hire flow surfaces
// rsx's findings consistently with what the rest of gym shows
// elsewhere. We use the kit logger so --quiet/--no-color carry over.
func printFindings(a *App, findings []events.PolicyFinding) {
	for _, f := range findings {
		if f.Message == "" {
			a.Logger().Warnf("[%s] %s", strings.ToUpper(f.Severity), f.Rule)
			continue
		}
		a.Logger().Warnf("[%s] %s: %s", strings.ToUpper(f.Severity), f.Rule, f.Message)
	}
}

func (a *App) runCoachList() error {
	userPath, userRepos, userOK, err := config.LoadUserRepositories()
	if err != nil {
		return err
	}
	projPath, projRepos, projOK, err := config.LoadProjectRepositories(a.CWD)
	if err != nil {
		return err
	}

	cache, _ := judge.NewCache()

	if a.docFormat() != "" {
		rows := []coachRow{}
		if userOK {
			for _, r := range userRepos {
				rows = append(rows, newCoachRow(cache, r, "user", userPath))
			}
		}
		if projOK {
			for _, r := range projRepos {
				rows = append(rows, newCoachRow(cache, r, "project", projPath))
			}
		}
		return a.emitDoc(rows)
	}

	if userOK {
		a.printlnf("user coaches (%s):", userPath)
		if len(userRepos) == 0 {
			a.printlnf("  - none")
		}
		for _, r := range userRepos {
			a.printlnf("  - %s%s%s: %s", r.Name, curatedFlag(r.Curated), scoreSuffix(cache, r.URL), r.URL)
		}
	} else {
		a.printlnf("user coaches: none (%s not found)", userPath)
	}

	if projOK {
		a.printlnf("project coaches (%s):", projPath)
		if len(projRepos) == 0 {
			a.printlnf("  - none")
		}
		for _, r := range projRepos {
			a.printlnf("  - %s%s%s: %s", r.Name, curatedFlag(r.Curated), scoreSuffix(cache, r.URL), r.URL)
		}
	}

	return nil
}

func curatedFlag(curated bool) string {
	if curated {
		return " curated"
	}
	return ""
}

// scoreSuffix returns " score=N/100 (verdict)" when a cached
// judgement exists for repoURL; empty string otherwise. Cache misses
// are silent — we never trigger a fresh rsx call from `coach list`
// (that's what `coach hire`'s sync gate is for).
func scoreSuffix(cache *judge.Cache, repoURL string) string {
	if cache == nil {
		return ""
	}
	j, ok, err := cache.Get(repoURL)
	if err != nil || !ok {
		return ""
	}
	if j.Verdict == "" {
		return fmt.Sprintf(" score=%d/100", j.Score)
	}
	return fmt.Sprintf(" score=%d/100 (%s)", j.Score, j.Verdict)
}

func (a *App) runCoachDismiss(global bool, noUpdate bool, selector string, dry *dryRun) error {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return errors.New("coach dismiss requires exactly one selector (name or url)")
	}
	target := "project"
	if global {
		target = "user"
	}
	if dry != nil {
		cfgPath, n, err := config.MatchRepositories(a.CWD, target, selector)
		if err != nil {
			return err
		}
		if n > 0 {
			dry.add("remove", "coach:"+selector, fmt.Sprintf("%d entry(ies) from %s", n, cfgPath), true)
			if !noUpdate {
				dry.add("write", "registry-index", "gym update after dismissing", true)
			}
		}
		return dry.render()
	}

	cfgPath, removed, err := config.RemoveRepository(a.CWD, target, selector)
	if err != nil {
		return err
	}
	scopeName := "project"
	if global {
		scopeName = "user"
	}
	if removed == 0 {
		a.setDoc(coachDismissDoc{Name: selector, Scope: scopeName, Config: cfgPath, Removed: 0, Action: "unchanged"})
		a.printlnf("no coaches matched %q", selector)
		return nil
	}
	a.setDoc(coachDismissDoc{Name: selector, Scope: scopeName, Config: cfgPath, Removed: removed, Action: "dismissed"})
	a.printlnf("dismissed %d coach(es) matching %q", removed, selector)
	a.printlnf("updated config: %s", cfgPath)
	if noUpdate {
		return nil
	}
	return a.runUpdate()
}

// coachRow is one coach source, as `coach list` and the coach verbs show
// it. Score and Verdict come from the judgement cache, when it holds one.
type coachRow struct {
	Name    string `json:"name" yaml:"name" table:"name"`
	URL     string `json:"url" yaml:"url" table:"url"`
	Curated bool   `json:"curated" yaml:"curated" table:"curated"`
	Scope   string `json:"scope" yaml:"scope" table:"scope"`
	Config  string `json:"config" yaml:"config" table:"config"`
	Score   *int   `json:"score,omitempty" yaml:"score,omitempty" table:"score"`
	Verdict string `json:"verdict,omitempty" yaml:"verdict,omitempty" table:"verdict"`
}

func newCoachRow(cache *judge.Cache, r config.RepositoryConfig, scope, cfgPath string) coachRow {
	row := coachRow{Name: r.Name, URL: r.URL, Curated: r.Curated, Scope: scope, Config: cfgPath}
	if cache != nil {
		if j, ok, err := cache.Get(r.URL); err == nil && ok {
			score := j.Score
			row.Score, row.Verdict = &score, j.Verdict
		}
	}
	return row
}

// coachResult is the coach `coach hire` added, in the fields of a
// coachRow plus what was done.
type coachResult struct {
	Name    string `json:"name" yaml:"name"`
	URL     string `json:"url" yaml:"url"`
	Curated bool   `json:"curated" yaml:"curated"`
	Scope   string `json:"scope" yaml:"scope"`
	Config  string `json:"config" yaml:"config"`
	Action  string `json:"action" yaml:"action"`
}

// coachDismissDoc is the result of `coach dismiss`: the selector given,
// the config it was removed from and how many coaches matched.
type coachDismissDoc struct {
	Name    string `json:"name" yaml:"name"`
	Scope   string `json:"scope" yaml:"scope"`
	Config  string `json:"config" yaml:"config"`
	Removed int    `json:"removed" yaml:"removed"`
	Action  string `json:"action" yaml:"action"`
}
