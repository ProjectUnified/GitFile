package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// --------------------------------------------------------------------------
// materialization
// --------------------------------------------------------------------------

func materialize(cfg map[string]any, root, upstreamDir, dest, mode string) error {
	if hook := cfgStr(cfg, "materialize"); hook != "" {
		env := os.Environ()
		env = append(env,
			"GITFILE_UPSTREAM="+upstreamDir,
			"GITFILE_DEST="+dest,
			"GITFILE_ROOT="+root,
			"GITFILE_MODE="+mode,
		)
		cmd := exec.Command("sh", "-c", hook)
		cmd.Dir = root
		cmd.Env = env
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			code := 1
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			}
			return fmt.Errorf("materialize command failed (%d): %s", code, hook)
		}
		return nil
	}

	specs, err := copySpecs(cfg)
	if err != nil {
		return err
	}
	if len(specs) == 0 {
		return fmt.Errorf("config needs 'materialize', or 'sources'/'source'/'modules' for the default copier")
	}
	for _, spec := range specs {
		src := joinRel(upstreamDir, spec.from)
		if !exists(src) {
			return fmt.Errorf("upstream has no such source: %s", spec.from)
		}
		out := joinRel(dest, spec.to)
		removePath(out)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if isDir(src) {
			if err := copyDir(src, out); err != nil {
				return err
			}
		} else {
			if err := copyFile(src, out); err != nil {
				return err
			}
		}
	}

	if v, ok := cfg["delete"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return fmt.Errorf("'delete' must be a list")
		}
		for _, item := range list {
			pattern := filepath.ToSlash(fmt.Sprint(item))
			matches, err := globPaths(dest, pattern)
			if err != nil {
				return err
			}
			for _, match := range matches {
				removePath(match)
			}
		}
	}

	if overlays := cfgStr(cfg, "overlays"); overlays != "" {
		overlayDir := joinRel(root, overlays)
		if isDir(overlayDir) {
			if err := copyTree(overlayDir, dest); err != nil {
				return err
			}
		}
	}
	return nil
}

func globPaths(root, pattern string) ([]string, error) {
	if !isDir(root) {
		return nil, nil
	}
	pattern = cleanRel(pattern)
	var matches []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if globMatch(pattern, filepath.ToSlash(rel)) {
			matches = append(matches, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return matches, nil
}

func globMatch(pattern, rel string) bool {
	pats := strings.Split(pattern, "/")
	parts := strings.Split(rel, "/")
	var match func(pi, si int) bool
	match = func(pi, si int) bool {
		for pi < len(pats) {
			if pats[pi] == "**" {
				// ** matches zero or more path segments
				for k := si; k <= len(parts); k++ {
					if match(pi+1, k) {
						return true
					}
				}
				return false
			}
			if si >= len(parts) {
				return false
			}
			ok, err := path.Match(pats[pi], parts[si])
			if err != nil || !ok {
				return false
			}
			pi++
			si++
		}
		return si == len(parts)
	}
	return match(0, 0)
}
