package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

var conflictStarts = []string{"<<<<<<< ", "||||||| ", ">>>>>>> "}

// --------------------------------------------------------------------------
// conflicts
// --------------------------------------------------------------------------

func hasConflicts(cfg map[string]any, root string) ([]string, error) {
	paths, err := sourcePaths(cfg)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for _, source := range paths {
		node := joinRel(root, source)
		var candidates []string
		if isFile(node) {
			candidates = []string{node}
		} else if isDir(node) {
			files, err := walkFiles(node)
			if err != nil {
				return nil, err
			}
			candidates = files
		} else {
			continue
		}
		for _, item := range candidates {
			rel, err := relSlash(root, item)
			if err != nil {
				return nil, err
			}
			ext := filepath.Ext(item)
			if ext == ".rej" || ext == ".orig" {
				found[rel] = true
				continue
			}
			data, err := os.ReadFile(item)
			if err != nil || !utf8.Valid(data) {
				continue
			}
			for _, line := range strings.Split(string(data), "\n") {
				hit := false
				for _, prefix := range conflictStarts {
					if strings.HasPrefix(line, prefix) {
						hit = true
						break
					}
				}
				if hit {
					found[rel] = true
					break
				}
			}
		}
	}
	result := make([]string, 0, len(found))
	for rel := range found {
		result = append(result, rel)
	}
	sort.Strings(result)
	return result, nil
}

func ensureRej(target, patchText, reason string) {
	rej := target + ".rej"
	if exists(rej) {
		return
	}
	_ = os.MkdirAll(filepath.Dir(rej), 0o755)
	_ = os.WriteFile(rej, []byte("# gitfile: this patch did not apply cleanly ("+reason+")\n\n"+patchText), 0o644)
}

func tryThreeWay(patchPath, rel, oldBaseline, baseline, target, root string) (int, bool, error) {
	oldFile := joinRel(oldBaseline, rel)
	newFile := joinRel(baseline, rel)
	if !isFile(oldFile) || !isFile(newFile) {
		return 0, false, nil
	}
	tmp, err := os.MkdirTemp("", "gitfile-*")
	if err != nil {
		return 0, false, err
	}
	defer os.RemoveAll(tmp)

	patchedOld := joinRel(tmp, rel)
	if err := os.MkdirAll(filepath.Dir(patchedOld), 0o755); err != nil {
		return 0, false, err
	}
	if err := copyFile(oldFile, patchedOld); err != nil {
		return 0, false, err
	}
	applied := gitRun(tmp, "apply", "-p1", "--whitespace=nowarn", patchPath)
	if applied.code != 0 {
		return 0, false, nil
	}
	merged := gitRun(root, "merge-file", "-p", "--diff3", patchedOld, oldFile, newFile)
	if merged.code < 0 || strings.Contains(strings.ToLower(merged.stderr), "error:") {
		return 0, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, false, err
	}
	if err := os.WriteFile(target, []byte(merged.stdout), 0o644); err != nil {
		return 0, false, err
	}
	return merged.code, true, nil
}

type applyResult struct {
	rel, state, detail string
}

func applyPatches(cfg map[string]any, root, patchesDir, baseline, oldBaseline string) ([]applyResult, error) {
	patches, err := listPatches(patchesDir)
	if err != nil {
		return nil, err
	}
	var results []applyResult
	for _, patch := range patches {
		text, err := validatePatch(patch)
		if err != nil {
			return nil, err
		}
		rel := relFromPatch(patch, patchesDir)
		target := joinRel(root, rel)
		proc := gitRun(root, "apply", "-p1", "--whitespace=nowarn", patch)
		if proc.code == 0 {
			results = append(results, applyResult{rel, "applied", ""})
			continue
		}
		kind := patchKind(text)
		if kind == "delete" && baseline != "" && !exists(joinRel(baseline, rel)) {
			results = append(results, applyResult{rel, "already-deleted", ""})
			continue
		}
		if oldBaseline != "" && kind == "modify" {
			merged, ok, err := tryThreeWay(patch, rel, oldBaseline, baseline, target, root)
			if err != nil {
				return nil, err
			}
			if ok {
				if merged == 0 {
					results = append(results, applyResult{rel, "rebased", ""})
					continue
				}
				if merged > 0 {
					results = append(results, applyResult{rel, "conflict", fmt.Sprintf("%d conflicted region(s)", merged)})
					continue
				}
			}
		}
		gitRun(root, "apply", "-p1", "--reject", "--whitespace=nowarn", patch)
		ensureRej(target, text, "patch did not apply")
		results = append(results, applyResult{rel, "conflict", fmt.Sprintf("rejected hunks written to %s.rej", rel)})
	}
	return results, nil
}
