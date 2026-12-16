package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	hunkRe       = regexp.MustCompile(`(?m)^@@ `)
	addNullRe    = regexp.MustCompile(`(?m)^--- /dev/null$`)
	delNullRe    = regexp.MustCompile(`(?m)^\+\+\+ /dev/null$`)
	tripleDashRe = regexp.MustCompile(`(?m)^--- `)
	triplePlusRe = regexp.MustCompile(`(?m)^\+\+\+ `)
)

// --------------------------------------------------------------------------
// patches
// --------------------------------------------------------------------------

func listPatches(patchesDir string) ([]string, error) {
	if !isDir(patchesDir) {
		return nil, nil
	}
	var patches []string
	err := filepath.WalkDir(patchesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".patch") {
			patches = append(patches, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(patches)
	return patches, nil
}

func relFromPatch(patch, patchesDir string) string {
	rel, err := relSlash(patchesDir, patch)
	if err != nil {
		return strings.TrimSuffix(filepath.Base(patch), ".patch")
	}
	return strings.TrimSuffix(rel, ".patch")
}

func patchKind(text string) string {
	add := addNullRe.MatchString(text)
	del := delNullRe.MatchString(text)
	if add && del {
		return "empty"
	}
	if add {
		return "add"
	}
	if del {
		return "delete"
	}
	return "modify"
}

func validatePatch(patch string) (string, error) {
	data, err := os.ReadFile(patch)
	if err != nil {
		return "", err
	}
	text := string(data)
	ndiff := len(tripleDashRe.FindAllStringIndex(text, -1))
	nplus := len(triplePlusRe.FindAllStringIndex(text, -1))
	if ndiff != 1 || nplus != 1 {
		return "", fmt.Errorf("%s must target exactly one file (found %d '---', %d '+++')", patch, ndiff, nplus)
	}
	if !hunkRe.MatchString(text) {
		return "", fmt.Errorf("%s has no hunks", patch)
	}
	return text, nil
}

func normalizeDiff(raw, rel, kind string) (string, error) {
	lines := splitLinesKeepEnds(raw)
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "--- ") {
			start = i
			break
		}
	}
	if start < 0 || len(lines) < start+2 || !strings.HasPrefix(lines[start+1], "+++ ") {
		return "", fmt.Errorf("could not generate a unified diff for %s", rel)
	}
	body := append([]string(nil), lines[start:]...)
	switch kind {
	case "add":
		body[0] = "--- /dev/null\n"
		body[1] = "+++ b/" + rel + "\n"
	case "delete":
		body[0] = "--- a/" + rel + "\n"
		body[1] = "+++ /dev/null\n"
	default:
		body[0] = "--- a/" + rel + "\n"
		body[1] = "+++ b/" + rel + "\n"
	}
	return strings.Join(body, ""), nil
}

func diffTwo(root, first, second string) (string, error) {
	res := gitRun(root, "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-renames",
		"--unified=3", "--", first, second)
	if res.code != 0 && res.code != 1 {
		return "", fmt.Errorf("git diff failed for %s / %s:\n%s", first, second, res.stderr)
	}
	return res.stdout, nil
}

func tempEmptyFile() (string, func(), error) {
	f, err := os.CreateTemp("", "gitfile-*")
	if err != nil {
		return "", nil, err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", nil, err
	}
	return name, func() { _ = os.Remove(name) }, nil
}

func makePatch(root, baseline, work, rel string) (string, bool, error) {
	baseFile := joinRel(baseline, rel)
	workFile := joinRel(work, rel)
	baseIs := isFile(baseFile)
	workIs := isFile(workFile)

	if baseIs && workIs {
		equal, err := filesEqual(baseFile, workFile)
		if err != nil {
			return "", false, err
		}
		if equal {
			return "", false, nil
		}
		first, err := relSlash(root, baseFile)
		if err != nil {
			return "", false, err
		}
		second, err := relSlash(root, workFile)
		if err != nil {
			return "", false, err
		}
		raw, err := diffTwo(root, first, second)
		if err != nil {
			return "", false, err
		}
		text, err := normalizeDiff(raw, rel, "modify")
		return text, err == nil, err
	}
	if workIs {
		empty, cleanup, err := tempEmptyFile()
		if err != nil {
			return "", false, err
		}
		defer cleanup()
		second, err := relSlash(root, workFile)
		if err != nil {
			return "", false, err
		}
		raw, err := diffTwo(root, empty, second)
		if err != nil {
			return "", false, err
		}
		text, err := normalizeDiff(raw, rel, "add")
		return text, err == nil, err
	}
	if baseIs {
		empty, cleanup, err := tempEmptyFile()
		if err != nil {
			return "", false, err
		}
		defer cleanup()
		first, err := relSlash(root, baseFile)
		if err != nil {
			return "", false, err
		}
		raw, err := diffTwo(root, first, empty)
		if err != nil {
			return "", false, err
		}
		text, err := normalizeDiff(raw, rel, "delete")
		return text, err == nil, err
	}
	return "", false, nil
}

func pruneEmptyDirs(root string) {
	if !isDir(root) {
		return
	}
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p != root && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool {
		return strings.Count(dirs[i], string(filepath.Separator)) > strings.Count(dirs[j], string(filepath.Separator))
	})
	for _, d := range dirs {
		_ = os.Remove(d)
	}
}

func regen(cfg map[string]any, root, patchesDir, baseline string) (int, error) {
	paths, err := sourcePaths(cfg)
	if err != nil {
		return 0, err
	}
	kept := map[string]bool{}
	for _, source := range paths {
		baseTree := joinRel(baseline, source)
		workTree := joinRel(root, source)
		rels := map[string]bool{}
		for _, tree := range []string{baseTree, workTree} {
			if isFile(tree) {
				rels[source] = true
			} else if isDir(tree) {
				files, err := walkFiles(tree)
				if err != nil {
					return 0, err
				}
				for _, item := range files {
					rel, err := filepath.Rel(tree, item)
					if err != nil {
						return 0, err
					}
					rels[path.Join(source, filepath.ToSlash(rel))] = true
				}
			}
		}
		relList := make([]string, 0, len(rels))
		for rel := range rels {
			relList = append(relList, rel)
		}
		sort.Strings(relList)
		for _, rel := range relList {
			text, ok, err := makePatch(root, baseline, root, rel)
			if err != nil {
				return 0, err
			}
			if !ok {
				continue
			}
			target := joinRel(patchesDir, rel+".patch")
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return 0, err
			}
			if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
				return 0, err
			}
			kept[absClean(target)] = true
		}
	}
	patches, err := listPatches(patchesDir)
	if err != nil {
		return 0, err
	}
	for _, patch := range patches {
		if !kept[absClean(patch)] {
			_ = os.Remove(patch)
		}
	}
	pruneEmptyDirs(patchesDir)
	return len(kept), nil
}
