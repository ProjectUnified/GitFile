package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const markerName = ".gitfile-applied"

// --------------------------------------------------------------------------
// commands
// --------------------------------------------------------------------------

type syncArgs struct{ noRegen bool }
type updateArgs struct{ force bool }
type revertArgs struct{ paths []string }
type applyArgs struct{ check bool }
type exportArgs struct {
	output  string
	stdout  bool
	noCheck bool
}

func ensureUpstream(cfg map[string]any, root, upstreamDir, ref string) error {
	url := cfgStr(cfg, "upstream")
	if url == "" {
		return fmt.Errorf("config needs an 'upstream' URL for sync")
	}
	if exists(upstreamDir) {
		have := gitRun(root, "-C", upstreamDir, "rev-parse", "HEAD")
		want := gitRun(root, "-C", upstreamDir, "rev-parse", "--verify", ref+"^{commit}")
		if have.code == 0 && want.code == 0 && strings.TrimSpace(have.stdout) == strings.TrimSpace(want.stdout) {
			return nil
		}
		_ = os.RemoveAll(upstreamDir)
	}
	if err := os.MkdirAll(filepath.Dir(upstreamDir), 0o755); err != nil {
		return err
	}
	if _, err := gitCheck(root, "clone", "--no-checkout", url, upstreamDir); err != nil {
		return err
	}
	checkout := gitRun(root, "-C", upstreamDir, "checkout", ref)
	if checkout.code != 0 {
		return fmt.Errorf("could not check out %s in %s:\n%s", ref, upstreamDir, strings.TrimSpace(checkout.stderr))
	}
	return nil
}

func readMarker(baseline string) (string, bool, error) {
	markerPath := joinRel(baseline, markerName)
	if !isFile(markerPath) {
		return "", false, nil
	}
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(data)), true, nil
}

func writeMarker(baseline, sha string) error {
	if err := os.MkdirAll(baseline, 0o755); err != nil {
		return err
	}
	return os.WriteFile(joinRel(baseline, markerName), []byte(sha+"\n"), 0o644)
}

func cmdUpdateRef(cfg map[string]any, root string) (int, error) {
	refPath, err := refFilePath(cfg, root)
	if err != nil {
		return 1, err
	}
	data, err := os.ReadFile(refPath)
	if err != nil {
		return 1, err
	}
	current := strings.TrimSpace(string(data))
	if current == "" {
		return 1, fmt.Errorf("upstream ref is empty")
	}
	url := cfgStr(cfg, "upstream")
	if url == "" {
		return 1, fmt.Errorf("config needs an 'upstream' URL")
	}
	res := gitRun(root, "ls-remote", url, "HEAD")
	if res.code != 0 {
		detail := strings.TrimSpace(res.stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.stdout)
		}
		return 1, fmt.Errorf("git ls-remote %s failed: %s", url, detail)
	}
	latest := ""
	for _, line := range strings.Split(res.stdout, "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 2 && parts[1] == "HEAD" {
			latest = parts[0]
			break
		}
		if latest == "" && len(parts) >= 1 {
			latest = parts[0]
		}
	}
	if latest == "" {
		return 1, fmt.Errorf("git ls-remote %s returned no HEAD", url)
	}
	if latest == current {
		fmt.Printf("upstream ref is up to date at %s\n", shortSHA(current))
		return 0, nil
	}
	perm := os.FileMode(0o644)
	if st, err := os.Stat(refPath); err == nil {
		perm = st.Mode().Perm()
	}
	if err := os.WriteFile(refPath, []byte(latest+"\n"), perm); err != nil {
		return 1, err
	}
	display, err := relSlash(root, refPath)
	if err != nil {
		display = refPath
	}
	fmt.Printf("updated %s: %s -> %s\n", display, shortSHA(current), shortSHA(latest))
	return 0, nil
}

func cmdSync(cfg map[string]any, root string, args syncArgs) (int, error) {
	patchesDir, baseline, upstreamDir, err := statePaths(cfg, root)
	if err != nil {
		return 1, err
	}
	ref, err := resolveRef(cfg, root)
	if err != nil {
		return 1, err
	}
	if err := ensureUpstream(cfg, root, upstreamDir, ref); err != nil {
		return 1, err
	}
	rev, err := gitCheck(root, "-C", upstreamDir, "rev-parse", "HEAD")
	if err != nil {
		return 1, err
	}
	newSHA := strings.TrimSpace(rev.stdout)
	oldSHA, hasOld, err := readMarker(baseline)
	if err != nil {
		return 1, err
	}
	changed := hasOld && oldSHA != newSHA

	prev := baseline + ".prev"
	if exists(prev) {
		_ = os.RemoveAll(prev)
	}
	defer os.RemoveAll(prev)
	oldBaseline := ""
	if changed && isDir(baseline) {
		if err := os.MkdirAll(filepath.Dir(prev), 0o755); err != nil {
			return 1, err
		}
		if err := os.Rename(baseline, prev); err != nil {
			return 1, err
		}
		oldBaseline = prev
		fmt.Printf("upstream moved %s -> %s; previous baseline kept for three-way merge\n", shortSHA(oldSHA), shortSHA(newSHA))
	}

	if err := materialize(cfg, root, upstreamDir, baseline, "baseline"); err != nil {
		return 1, err
	}
	if err := materialize(cfg, root, upstreamDir, root, "work"); err != nil {
		return 1, err
	}
	results, err := applyPatches(cfg, root, patchesDir, baseline, oldBaseline)
	if err != nil {
		return 1, err
	}
	if err := writeMarker(baseline, newSHA); err != nil {
		return 1, err
	}

	conflicts := 0
	rebased := 0
	for _, r := range results {
		if r.state == "conflict" {
			conflicts++
		}
		if r.state == "rebased" || r.state == "already-deleted" {
			rebased++
		}
	}
	fmt.Printf("synced %s: %d patch(es), %d applied, %d rebased/obsolete, %d conflict(s)\n",
		shortSHA(newSHA), len(results), len(results)-rebased-conflicts, rebased, conflicts)
	for _, r := range results {
		if r.state == "rebased" || r.state == "already-deleted" || r.state == "conflict" {
			suffix := ""
			if r.detail != "" {
				suffix = " (" + r.detail + ")"
			}
			fmt.Printf("  %-15s %s%s\n", r.state, r.rel, suffix)
		}
	}
	if conflicts > 0 {
		fmt.Println("")
		fmt.Println("Resolve the conflicts above (merge markers and/or .rej files),")
		fmt.Println("then run: gitfile update")
		return 1, nil
	}
	if rebased > 0 && !args.noRegen {
		count, err := regen(cfg, root, patchesDir, baseline)
		if err != nil {
			return 1, err
		}
		fmt.Printf("rebased %d patch(es) against the new baseline; %d patch(es) now recorded\n", rebased, count)
	}
	return 0, nil
}

func cmdUpdate(cfg map[string]any, root string, args updateArgs) (int, error) {
	patchesDir, baseline, _, err := statePaths(cfg, root)
	if err != nil {
		return 1, err
	}
	if !isFile(joinRel(baseline, markerName)) {
		return 1, fmt.Errorf("baseline marker missing; run `gitfile sync` first")
	}
	conflicts, err := hasConflicts(cfg, root)
	if err != nil {
		return 1, err
	}
	if len(conflicts) > 0 && !args.force {
		shown := conflicts
		if len(shown) > 20 {
			shown = shown[:20]
		}
		lines := make([]string, len(shown))
		for i, c := range shown {
			lines[i] = "  " + c
		}
		return 1, fmt.Errorf("unresolved conflicts:\n%s\nResolve them and remove the .rej files, or pass --force to record anyway.", strings.Join(lines, "\n"))
	}
	count, err := regen(cfg, root, patchesDir, baseline)
	if err != nil {
		return 1, err
	}
	rel, _ := relSlash(root, patchesDir)
	fmt.Printf("regenerated %d per-file patch(es) under %s\n", count, rel)
	return 0, nil
}

func cmdRevert(cfg map[string]any, root string, args revertArgs) (int, error) {
	patchesDir, baseline, _, err := statePaths(cfg, root)
	if err != nil {
		return 1, err
	}
	if !isFile(joinRel(baseline, markerName)) {
		return 1, fmt.Errorf("baseline marker missing; run `gitfile sync` first")
	}
	allowed, err := sourcePaths(cfg)
	if err != nil {
		return 1, err
	}
	rels := map[string]bool{}
	for _, raw := range args.paths {
		if !safeRel(raw) {
			return 1, fmt.Errorf("path must be relative and stay inside root: %s", raw)
		}
		relStr := strings.TrimRight(cleanRel(raw), "/")
		under := false
		for _, p := range allowed {
			if relStr == p || strings.HasPrefix(relStr, p+"/") {
				under = true
				break
			}
		}
		if !under {
			return 1, fmt.Errorf("path is not under a configured source path: %s", raw)
		}
		for _, tree := range []string{root, baseline} {
			node := joinRel(tree, relStr)
			if isFile(node) {
				rels[relStr] = true
			} else if isDir(node) {
				files, err := walkFiles(node)
				if err != nil {
					return 1, err
				}
				for _, item := range files {
					rel, err := filepath.Rel(node, item)
					if err != nil {
						return 1, err
					}
					rels[path.Join(relStr, filepath.ToSlash(rel))] = true
				}
			}
		}
	}
	if len(rels) == 0 {
		return 1, fmt.Errorf("nothing to revert under: %s", strings.Join(args.paths, ", "))
	}
	relList := make([]string, 0, len(rels))
	for rel := range rels {
		relList = append(relList, rel)
	}
	sort.Strings(relList)

	restored, deleted, dropped := 0, 0, 0
	for _, rel := range relList {
		workFile := joinRel(root, rel)
		baseFile := joinRel(baseline, rel)
		if isFile(baseFile) {
			unchanged := false
			if isFile(workFile) {
				equal, err := filesEqual(baseFile, workFile)
				if err != nil {
					return 1, err
				}
				unchanged = equal
			}
			if !unchanged {
				if err := copyFile(baseFile, workFile); err != nil {
					return 1, err
				}
				restored++
			}
		} else if exists(workFile) {
			removePath(workFile)
			deleted++
		}
		for _, suffix := range []string{".rej", ".orig"} {
			artifact := workFile + suffix
			if exists(artifact) {
				_ = os.Remove(artifact)
			}
		}
		patch := joinRel(patchesDir, rel+".patch")
		if exists(patch) {
			_ = os.Remove(patch)
			dropped++
		}
	}
	pruneEmptyDirs(patchesDir)
	fmt.Printf("reverted %d file(s) (%d restored, %d deleted); removed %d patch(es)\n",
		len(rels), restored, deleted, dropped)
	return 0, nil
}

func cmdApply(cfg map[string]any, root string, args applyArgs) (int, error) {
	patchesDir, baseline, _, err := statePaths(cfg, root)
	if err != nil {
		return 1, err
	}
	if args.check {
		patches, err := listPatches(patchesDir)
		if err != nil {
			return 1, err
		}
		type failure struct{ rel, detail string }
		var failures []failure
		for _, patch := range patches {
			if _, err := validatePatch(patch); err != nil {
				return 1, err
			}
			proc := gitRun(root, "apply", "--check", "-p1", "--whitespace=nowarn", patch)
			if proc.code != 0 {
				failures = append(failures, failure{relFromPatch(patch, patchesDir), strings.TrimSpace(proc.stderr)})
			}
		}
		if len(failures) > 0 {
			for _, f := range failures {
				fmt.Printf("FAIL %s\n%s\n", f.rel, f.detail)
			}
			return 1, nil
		}
		fmt.Printf("all %d patch(es) apply cleanly\n", len(patches))
		return 0, nil
	}
	baselineIfDir := ""
	if isDir(baseline) {
		baselineIfDir = baseline
	}
	results, err := applyPatches(cfg, root, patchesDir, baselineIfDir, "")
	if err != nil {
		return 1, err
	}
	conflicts := 0
	for _, r := range results {
		if r.state == "conflict" {
			conflicts++
		}
	}
	fmt.Printf("applied %d patch(es), %d conflict(s)\n", len(results), conflicts)
	for _, r := range results {
		if r.state == "conflict" {
			fmt.Printf("  conflict %s\n", r.rel)
		}
	}
	if conflicts > 0 {
		return 1, nil
	}
	return 0, nil
}

func rewriteRules(cfg map[string]any) ([][]string, error) {
	v, ok := cfg["exportRewrite"]
	if !ok || v == nil {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("exportRewrite entries must be [from, to] pairs")
	}
	rules := make([][]string, 0, len(list))
	for _, item := range list {
		arr, ok := item.([]any)
		if !ok || len(arr) != 2 {
			return nil, fmt.Errorf("exportRewrite entries must be [from, to] pairs")
		}
		rules = append(rules, []string{fmt.Sprint(arr[0]), fmt.Sprint(arr[1])})
	}
	return rules, nil
}

func rewritePatchPaths(text string, rules [][]string) string {
	if len(rules) == 0 {
		return text
	}
	remap := func(p string) string {
		for _, rule := range rules {
			if strings.HasPrefix(p, rule[0]) {
				return rule[1] + p[len(rule[0]):]
			}
		}
		return p
	}
	var out strings.Builder
	for _, line := range splitLinesKeepEnds(text) {
		if strings.HasPrefix(line, "--- ") && !strings.HasPrefix(line, "--- /dev/null") {
			p := strings.TrimRight(line[4:], "\n")
			if strings.HasPrefix(p, "a/") {
				p = p[2:]
			}
			out.WriteString("--- a/" + remap(p) + "\n")
		} else if strings.HasPrefix(line, "+++ ") && !strings.HasPrefix(line, "+++ /dev/null") {
			p := strings.TrimRight(line[4:], "\n")
			if strings.HasPrefix(p, "b/") {
				p = p[2:]
			}
			out.WriteString("+++ b/" + remap(p) + "\n")
		} else {
			out.WriteString(line)
		}
	}
	return out.String()
}

func cmdExport(cfg map[string]any, root string, args exportArgs) (int, error) {
	patchesDir, _, upstreamDir, err := statePaths(cfg, root)
	if err != nil {
		return 1, err
	}
	patches, err := listPatches(patchesDir)
	if err != nil {
		return 1, err
	}
	if len(patches) == 0 {
		return 1, fmt.Errorf("no patches to export under %s", patchesDir)
	}
	rules, err := rewriteRules(cfg)
	if err != nil {
		return 1, err
	}
	var chunks []string
	for _, patch := range patches {
		text, err := validatePatch(patch)
		if err != nil {
			return 1, err
		}
		text = rewritePatchPaths(text, rules)
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		chunks = append(chunks, text)
	}
	combined := strings.Join(chunks, "")

	if args.stdout {
		fmt.Print(combined)
		return 0, nil
	}
	var out string
	if args.output != "" {
		out = args.output
		if !filepath.IsAbs(out) {
			out = joinRel(root, out)
		}
	} else {
		out = joinRel(root, cfgStrDefault(cfg, "exportFile", "gitfile.patch"))
	}
	out = filepath.Clean(out)
	if withinDir(patchesDir, out) {
		return 1, fmt.Errorf("export file must not live inside the per-file patch root: %s", out)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return 1, err
	}
	if err := os.WriteFile(out, []byte(combined), 0o644); err != nil {
		return 1, err
	}
	fmt.Printf("exported %d per-file patch(es) to %s\n", len(patches), out)

	if !args.noCheck && isDir(upstreamDir) {
		proc := gitRun(upstreamDir, "apply", "--check", "-p1", "--whitespace=nowarn", out)
		if proc.code != 0 {
			return 1, fmt.Errorf("combined patch does not apply to the upstream checkout:\n%s\nSet 'exportRewrite' in the config if fork paths differ from upstream.", strings.TrimSpace(proc.stderr))
		}
		rel, _ := relSlash(root, upstreamDir)
		fmt.Printf("verified against upstream checkout at %s\n", rel)
	}
	return 0, nil
}

func cmdStatus(cfg map[string]any, root string) (int, error) {
	patchesDir, baseline, _, err := statePaths(cfg, root)
	if err != nil {
		return 1, err
	}
	patches, err := listPatches(patchesDir)
	if err != nil {
		return 1, err
	}
	sha, hasSHA, err := readMarker(baseline)
	if err != nil {
		return 1, err
	}
	displaySHA := "missing"
	if hasSHA && sha != "" {
		displaySHA = sha
	}
	fmt.Printf("root:     %s\n", root)
	patchesRel, _ := relSlash(root, patchesDir)
	fmt.Printf("patches:  %d in %s\n", len(patches), patchesRel)
	baselineRel, _ := relSlash(root, baseline)
	fmt.Printf("baseline: %s (ref %s)\n", baselineRel, displaySHA)
	for _, patch := range patches {
		rel := relFromPatch(patch, patchesDir)
		proc := gitRun(root, "apply", "--reverse", "--check", "-p1", patch)
		state := "not applied"
		if proc.code == 0 {
			state = "applied"
		}
		fmt.Printf("  %-11s %s\n", state, rel)
	}
	conflicts, err := hasConflicts(cfg, root)
	if err != nil {
		return 1, err
	}
	if len(conflicts) > 0 {
		fmt.Println("conflicts:")
		for _, item := range conflicts {
			fmt.Println("  " + item)
		}
	}
	return 0, nil
}
