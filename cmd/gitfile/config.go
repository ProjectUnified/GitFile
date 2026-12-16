package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// --------------------------------------------------------------------------
// configuration
// --------------------------------------------------------------------------

func cfgStr(cfg map[string]any, key string) string {
	v, ok := cfg[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func cfgStrDefault(cfg map[string]any, key, def string) string {
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func loadConfig(cfgArg, rootOverride string) (map[string]any, string, error) {
	cfgPath := cfgArg
	if !filepath.IsAbs(cfgPath) {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, "", err
		}
		cfgPath = filepath.Join(cwd, cfgPath)
	}
	cfgPath = resolvePath(cfgPath)
	if !isFile(cfgPath) {
		return nil, "", fmt.Errorf("config not found: %s", cfgPath)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, "", err
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, "", fmt.Errorf("invalid JSON in %s: %s", cfgPath, err)
	}
	cfg, ok := raw.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("%s must contain a JSON object", cfgPath)
	}
	root := filepath.Dir(cfgPath)
	if rootOverride != "" {
		if !filepath.IsAbs(rootOverride) {
			cwd, err := os.Getwd()
			if err != nil {
				return nil, "", err
			}
			rootOverride = filepath.Join(cwd, rootOverride)
		}
		root = rootOverride
	}
	root = resolvePath(root)
	return cfg, root, nil
}

func statePaths(cfg map[string]any, root string) (string, string, string, error) {
	patches := joinRel(root, cfgStrDefault(cfg, "patches", "patches"))
	baseline := joinRel(root, cfgStrDefault(cfg, "baselineDir", ".gitfile/baseline"))
	upstream := joinRel(root, cfgStrDefault(cfg, "upstreamDir", ".gitfile/upstream"))
	for _, p := range []string{patches, baseline, upstream} {
		if !withinDir(root, resolvePath(p)) {
			return "", "", "", fmt.Errorf("state directories must live inside the project root: %s", p)
		}
	}
	return patches, baseline, upstream, nil
}

type copySpec struct {
	from, to string
}

func copySpecs(cfg map[string]any) ([]copySpec, error) {
	if v, ok := cfg["sources"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("'sources' must be a list")
		}
		var specs []copySpec
		for _, item := range list {
			switch it := item.(type) {
			case map[string]any:
				fromV, ok1 := it["from"]
				toV, ok2 := it["to"]
				if !ok1 || !ok2 {
					return nil, fmt.Errorf("each 'sources' entry needs 'from' and 'to'")
				}
				specs = append(specs, copySpec{fmt.Sprint(fromV), fmt.Sprint(toV)})
			case []any:
				if len(it) != 2 {
					return nil, fmt.Errorf("invalid 'sources' entry: %#v", item)
				}
				specs = append(specs, copySpec{fmt.Sprint(it[0]), fmt.Sprint(it[1])})
			case string:
				specs = append(specs, copySpec{it, it})
			default:
				return nil, fmt.Errorf("invalid 'sources' entry: %#v", item)
			}
		}
		return specs, nil
	}
	if source := cfgStr(cfg, "source"); source != "" {
		return []copySpec{{source, source}}, nil
	}
	if v, ok := cfg["modules"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("'modules' must be a list")
		}
		var specs []copySpec
		for _, item := range list {
			m := strings.TrimRight(fmt.Sprint(item), "/") + "/src"
			specs = append(specs, copySpec{m, m})
		}
		return specs, nil
	}
	return nil, nil
}

func sourcePaths(cfg map[string]any) ([]string, error) {
	var raw []any
	if v, ok := cfg["paths"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("'paths' must be a list")
		}
		if len(list) > 0 {
			raw = list
		}
	}
	if raw == nil {
		specs, err := copySpecs(cfg)
		if err != nil {
			return nil, err
		}
		for _, s := range specs {
			raw = append(raw, s.to)
		}
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("config needs 'paths', 'sources', 'source', or 'modules'")
	}
	var result []string
	for _, item := range raw {
		p := fmt.Sprint(item)
		if !safeRel(p) {
			return nil, fmt.Errorf("path must be relative and stay inside root: %s", p)
		}
		result = append(result, cleanRel(p))
	}
	return result, nil
}

func refFilePath(cfg map[string]any, root string) (string, error) {
	if refFile := cfgStr(cfg, "refFile"); refFile != "" {
		refPath := joinRel(root, refFile)
		if !isFile(refPath) {
			return "", fmt.Errorf("refFile not found: %s", refPath)
		}
		return refPath, nil
	}
	if v, ok := cfg["ref"]; ok && v != nil {
		value := fmt.Sprint(v)
		if value != "" {
			candidate := joinRel(root, value)
			if isFile(candidate) {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("config needs 'refFile' (or 'ref' pointing at a file) to update the upstream ref")
}

func resolveRef(cfg map[string]any, root string) (string, error) {
	if refFile := cfgStr(cfg, "refFile"); refFile != "" {
		refPath := joinRel(root, refFile)
		if !isFile(refPath) {
			return "", fmt.Errorf("refFile not found: %s", refPath)
		}
		data, err := os.ReadFile(refPath)
		if err != nil {
			return "", err
		}
		ref := strings.TrimSpace(string(data))
		if ref == "" {
			return "", fmt.Errorf("upstream ref is empty")
		}
		return ref, nil
	}
	if v, ok := cfg["ref"]; ok && v != nil {
		value := fmt.Sprint(v)
		if value != "" {
			candidate := joinRel(root, value)
			if isFile(candidate) {
				data, err := os.ReadFile(candidate)
				if err != nil {
					return "", err
				}
				value = strings.TrimSpace(string(data))
			}
			if value == "" {
				return "", fmt.Errorf("upstream ref is empty")
			}
			return value, nil
		}
	}
	return "", fmt.Errorf("config needs 'ref' or 'refFile'")
}
