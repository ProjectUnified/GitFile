package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	fooSource = `package demo;

public class Foo {
    public int value() {
        return 1;
    }
}
`
	barSource = `package demo;

public class Bar {
    public int value() {
        return 2;
    }
}
`
	pomSource = `<project>
  <version>1</version>
</project>
`
)

var gitfileBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gitfile-test-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	gitfileBin = filepath.Join(dir, "gitfile")
	cmd := exec.Command("go", "build", "-o", gitfileBin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "go build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func runGit(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("command failed: git %s\n%s", strings.Join(args, " "), out)
	}
	return string(out)
}

func runGitfile(t *testing.T, cwd string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(gitfileBin, args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	}
	t.Fatalf("running gitfile failed: %v", err)
	return "", 1
}

func mustOK(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	out, code := runGitfile(t, cwd, args...)
	if code != 0 {
		t.Fatalf("gitfile %s failed (%d):\n%s", strings.Join(args, " "), code, out)
	}
	return out
}

func mustContain(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Fatalf("expected %q in:\n%s", want, text)
	}
}

func mustNotContain(t *testing.T, text, want string) {
	t.Helper()
	if strings.Contains(text, want) {
		t.Fatalf("unexpected %q in:\n%s", want, text)
	}
}

func mustEqual(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func writeJSON(t *testing.T, p string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, string(data))
}

func readJSON(t *testing.T, p string) map[string]any {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal([]byte(readFile(t, p)), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

type testEnv struct {
	t                 *testing.T
	tmp               string
	upstream, project string
	ref               string
}

func newTestEnv(t *testing.T) *testEnv {
	e := &testEnv{t: t, tmp: t.TempDir()}
	e.upstream = filepath.Join(e.tmp, "upstream")
	e.project = filepath.Join(e.tmp, "project")
	if err := os.MkdirAll(e.upstream, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, e.upstream, "init", "-q")
	runGit(t, e.upstream, "config", "user.email", "test@example.com")
	runGit(t, e.upstream, "config", "user.name", "Test")
	writeFile(t, filepath.Join(e.upstream, "mod/src/main/java/demo/Foo.java"), fooSource)
	writeFile(t, filepath.Join(e.upstream, "mod/src/main/java/demo/Bar.java"), barSource)
	runGit(t, e.upstream, "add", "-A")
	runGit(t, e.upstream, "commit", "-qm", "initial")
	e.ref = strings.TrimSpace(runGit(t, e.upstream, "rev-parse", "HEAD"))

	if err := os.MkdirAll(e.project, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.project, "upstream.ref"), e.ref+"\n")
	writeJSON(t, filepath.Join(e.project, "gitfile.json"), map[string]any{
		"upstream":    e.upstream,
		"refFile":     "upstream.ref",
		"patches":     "patches",
		"baselineDir": ".gitfile/baseline",
		"upstreamDir": ".gitfile/upstream",
		"modules":     []string{"mod"},
	})
	return e
}

func (e *testEnv) bumpUpstream(rel, text string) {
	e.t.Helper()
	writeFile(e.t, filepath.Join(e.upstream, rel), text)
	runGit(e.t, e.upstream, "add", "-A")
	runGit(e.t, e.upstream, "commit", "-qm", "upstream change")
	e.ref = strings.TrimSpace(runGit(e.t, e.upstream, "rev-parse", "HEAD"))
	writeFile(e.t, filepath.Join(e.project, "upstream.ref"), e.ref+"\n")
}

func (e *testEnv) foo() string {
	return filepath.Join(e.project, "mod/src/main/java/demo/Foo.java")
}

func (e *testEnv) bar() string {
	return filepath.Join(e.project, "mod/src/main/java/demo/Bar.java")
}

func (e *testEnv) patch(rel string) string {
	return filepath.Join(e.project, "patches", filepath.FromSlash(rel)+".patch")
}

func TestUpdateRefPointsRefFileAtUpstreamHead(t *testing.T) {
	e := newTestEnv(t)
	out := mustOK(t, e.project, "update-ref")
	mustContain(t, out, "up to date")
	mustEqual(t, strings.TrimSpace(readFile(t, filepath.Join(e.project, "upstream.ref"))), e.ref)

	writeFile(t, filepath.Join(e.upstream, "mod/src/main/java/demo/Bar.java"), strings.Replace(barSource, "return 2;", "return 3;", 1))
	runGit(t, e.upstream, "add", "-A")
	runGit(t, e.upstream, "commit", "-qm", "upstream change")
	newRef := strings.TrimSpace(runGit(t, e.upstream, "rev-parse", "HEAD"))

	out = mustOK(t, e.project, "update-ref")
	mustContain(t, out, "updated upstream.ref")
	mustEqual(t, strings.TrimSpace(readFile(t, filepath.Join(e.project, "upstream.ref"))), newRef)
	mustOK(t, e.project, "sync")
}

func TestSyncCreatesWorkTree(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	mustEqual(t, readFile(t, e.foo()), fooSource)
	if _, err := os.Stat(filepath.Join(e.project, ".gitfile/baseline/.gitfile-applied")); err != nil {
		t.Fatal(err)
	}
}

func TestEditThenUpdateWritesOnePatchPerFile(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, e.project, "update")
	patchText := readFile(t, e.patch("mod/src/main/java/demo/Foo.java"))
	mustContain(t, patchText, "-        return 1;")
	mustContain(t, patchText, "+        return 42;")
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/Bar.java")); err == nil {
		t.Fatal("Bar patch should not exist")
	}
}

func TestCleanUpstreamChangeKeepsPatchAndRebases(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "public class Foo {", "// our change\npublic class Foo {", 1))
	mustOK(t, e.project, "update")

	e.bumpUpstream("mod/src/main/java/demo/Bar.java", strings.Replace(barSource, "return 2;", "return 3;", 1))
	out := mustOK(t, e.project, "sync")
	mustContain(t, out, "0 conflict(s)")

	e.bumpUpstream("mod/src/main/java/demo/Foo.java", strings.Replace(fooSource, "return 1;", "return 7;", 1))
	out = mustOK(t, e.project, "sync")
	mustContain(t, out, "rebased")
	merged := readFile(t, e.foo())
	mustContain(t, merged, "// our change")
	mustContain(t, merged, "return 7;")
	mustNotContain(t, merged, "return 42;")
}

func TestConflictingUpstreamChangeMarksConflictAndUpdateRefuses(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, e.project, "update")

	e.bumpUpstream("mod/src/main/java/demo/Foo.java", strings.Replace(fooSource, "return 1;", "return 99;", 1))
	out, code := runGitfile(t, e.project, "sync")
	if code != 1 {
		t.Fatalf("expected sync exit 1, got %d:\n%s", code, out)
	}
	mustContain(t, out, "conflict")
	text := readFile(t, e.foo())
	mustContain(t, text, "<<<<<<<")
	mustContain(t, text, "return 42;")
	mustContain(t, text, "return 99;")

	blocked, code := runGitfile(t, e.project, "update")
	if code != 1 {
		t.Fatalf("expected update exit 1, got %d:\n%s", code, blocked)
	}
	mustContain(t, blocked, "unresolved conflicts")

	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, e.project, "update", "--force")
	patchText := readFile(t, e.patch("mod/src/main/java/demo/Foo.java"))
	mustContain(t, patchText, "+        return 42;")
	mustNotContain(t, patchText, "<<<<<<<")
}

func TestUpstreamDeletesModifiedFileIsConflict(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, e.project, "update")

	if err := os.Remove(filepath.Join(e.upstream, "mod/src/main/java/demo/Foo.java")); err != nil {
		t.Fatal(err)
	}
	runGit(t, e.upstream, "add", "-A")
	runGit(t, e.upstream, "commit", "-qm", "delete Foo")
	e.ref = strings.TrimSpace(runGit(t, e.upstream, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(e.project, "upstream.ref"), e.ref+"\n")

	out, code := runGitfile(t, e.project, "sync")
	if code != 1 {
		t.Fatalf("expected sync exit 1, got %d:\n%s", code, out)
	}
	mustContain(t, out, "conflict")
	if _, err := os.Stat(e.foo() + ".rej"); err != nil {
		t.Fatalf("expected .rej file: %v", err)
	}
}

func TestOurDeletionBecomesObsoleteWhenUpstreamDeletesToo(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	if err := os.Remove(e.bar()); err != nil {
		t.Fatal(err)
	}
	mustOK(t, e.project, "update")
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/Bar.java")); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(e.upstream, "mod/src/main/java/demo/Bar.java")); err != nil {
		t.Fatal(err)
	}
	runGit(t, e.upstream, "add", "-A")
	runGit(t, e.upstream, "commit", "-qm", "delete Bar upstream")
	e.ref = strings.TrimSpace(runGit(t, e.upstream, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(e.project, "upstream.ref"), e.ref+"\n")

	out := mustOK(t, e.project, "sync")
	mustContain(t, out, "already-deleted")
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/Bar.java")); err == nil {
		t.Fatal("Bar patch should have been dropped")
	}
}

func TestNewFilesAndDeletionsRoundTrip(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	newFile := filepath.Join(e.project, "mod/src/main/java/demo/New.java")
	writeFile(t, newFile, "package demo;\nclass New {}\n")
	if err := os.Remove(e.bar()); err != nil {
		t.Fatal(err)
	}
	mustOK(t, e.project, "update")

	mustContain(t, readFile(t, e.patch("mod/src/main/java/demo/New.java")), "+package demo;")
	delPatch := readFile(t, e.patch("mod/src/main/java/demo/Bar.java"))
	mustContain(t, delPatch, "+ /dev/null")

	mustOK(t, e.project, "sync")
	if _, err := os.Stat(newFile); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.bar()); err == nil {
		t.Fatal("Bar should not exist after sync")
	}
}

func TestCustomMaterializeHookReceivesEnv(t *testing.T) {
	e := newTestEnv(t)
	hook := filepath.Join(e.project, "hook.sh")
	writeFile(t, hook,
		"#!/bin/sh\n"+
			"set -e\n"+
			"rm -rf \"$GITFILE_DEST/mod/src\"\n"+
			"mkdir -p \"$GITFILE_DEST/mod/src\"\n"+
			"cp -a \"$GITFILE_UPSTREAM/mod/src/.\" \"$GITFILE_DEST/mod/src/\"\n"+
			"echo \"$GITFILE_MODE\" >> \"$GITFILE_DEST/modes.txt\"\n")
	cfg := readJSON(t, filepath.Join(e.project, "gitfile.json"))
	delete(cfg, "modules")
	cfg["paths"] = []string{"mod/src"}
	cfg["materialize"] = "sh hook.sh"
	writeJSON(t, filepath.Join(e.project, "gitfile.json"), cfg)

	mustOK(t, e.project, "sync")
	mustEqual(t, readFile(t, e.foo()), fooSource)
	mustContain(t, readFile(t, filepath.Join(e.project, "modes.txt")), "work")
}

func TestSingleModuleProjectWithRootSrc(t *testing.T) {
	tmp := t.TempDir()
	up := filepath.Join(tmp, "single-upstream")
	proj := filepath.Join(tmp, "single-project")
	if err := os.MkdirAll(up, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, up, "init", "-q")
	runGit(t, up, "config", "user.email", "test@example.com")
	runGit(t, up, "config", "user.name", "Test")
	writeFile(t, filepath.Join(up, "src/main/java/demo/Foo.java"), fooSource)
	runGit(t, up, "add", "-A")
	runGit(t, up, "commit", "-qm", "initial")
	ref := strings.TrimSpace(runGit(t, up, "rev-parse", "HEAD"))

	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(proj, "upstream.ref"), ref+"\n")
	writeJSON(t, filepath.Join(proj, "gitfile.json"), map[string]any{
		"upstream": up,
		"refFile":  "upstream.ref",
		"sources":  [][]string{{"src", "src"}},
	})

	mustOK(t, proj, "sync")
	foo := filepath.Join(proj, "src/main/java/demo/Foo.java")
	mustEqual(t, readFile(t, foo), fooSource)

	writeFile(t, foo, strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, proj, "update")
	patch := filepath.Join(proj, "patches/src/main/java/demo/Foo.java.patch")
	mustContain(t, readFile(t, patch), "-- a/src/main/java/demo/Foo.java")

	result := mustOK(t, proj, "export", "-o", "fork.patch")
	mustContain(t, result, "verified against upstream")
}

func TestRootFileAndSrcArePatchedTogether(t *testing.T) {
	tmp := t.TempDir()
	up := filepath.Join(tmp, "root-upstream")
	proj := filepath.Join(tmp, "root-project")
	if err := os.MkdirAll(up, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, up, "init", "-q")
	runGit(t, up, "config", "user.email", "test@example.com")
	runGit(t, up, "config", "user.name", "Test")
	writeFile(t, filepath.Join(up, "src/main/java/demo/Foo.java"), fooSource)
	writeFile(t, filepath.Join(up, "pom.xml"), pomSource)
	runGit(t, up, "add", "-A")
	runGit(t, up, "commit", "-qm", "initial")
	ref := strings.TrimSpace(runGit(t, up, "rev-parse", "HEAD"))

	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(proj, "upstream.ref"), ref+"\n")
	writeJSON(t, filepath.Join(proj, "gitfile.json"), map[string]any{
		"upstream": up,
		"refFile":  "upstream.ref",
		"sources":  [][]string{{"src", "src"}, {"pom.xml", "pom.xml"}},
	})

	mustOK(t, proj, "sync")
	mustEqual(t, readFile(t, filepath.Join(proj, "pom.xml")), pomSource)

	writeFile(t, filepath.Join(proj, "pom.xml"), strings.Replace(pomSource, "<version>1</version>", "<version>2</version>", 1))
	writeFile(t, filepath.Join(proj, "src/main/java/demo/Foo.java"), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, proj, "update")

	pomPatch := readFile(t, filepath.Join(proj, "patches/pom.xml.patch"))
	mustContain(t, pomPatch, "--- a/pom.xml")
	mustContain(t, pomPatch, "+  <version>2</version>")
	if _, err := os.Stat(filepath.Join(proj, "patches/src/main/java/demo/Foo.java.patch")); err != nil {
		t.Fatal(err)
	}

	result := mustOK(t, proj, "export", "-o", "fork.patch")
	mustContain(t, result, "verified against upstream")
	mustContain(t, readFile(t, filepath.Join(proj, "fork.patch")), "--- a/pom.xml")
}

func TestExportCombinedPatchAppliesToUpstream(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	if err := os.Remove(e.bar()); err != nil {
		t.Fatal(err)
	}
	mustOK(t, e.project, "update")

	result := mustOK(t, e.project, "export", "-o", "combined.patch")
	mustContain(t, result, "verified against upstream")
	combined := readFile(t, filepath.Join(e.project, "combined.patch"))
	mustContain(t, combined, "--- a/mod/src/main/java/demo/Foo.java")
	mustContain(t, combined, "+++ /dev/null")

	checkout := filepath.Join(e.tmp, "checkout")
	runGit(t, e.tmp, "clone", "-q", e.upstream, checkout)
	runGit(t, checkout, "apply", "-p1", filepath.Join(e.project, "combined.patch"))
	mustContain(t, readFile(t, filepath.Join(checkout, "mod/src/main/java/demo/Foo.java")), "return 42;")
	if _, err := os.Stat(filepath.Join(checkout, "mod/src/main/java/demo/Bar.java")); err == nil {
		t.Fatal("Bar should be deleted")
	}
}

func TestExportRewriteTargetsDifferentUpstreamLayout(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	mustOK(t, e.project, "update")

	cfgPath := filepath.Join(e.project, "gitfile.json")
	cfg := readJSON(t, cfgPath)
	cfg["exportRewrite"] = [][]string{{"mod/src/", "src/"}}
	writeJSON(t, cfgPath, cfg)

	mustOK(t, e.project, "export", "-o", "rewritten.patch", "--no-check")
	combined := readFile(t, filepath.Join(e.project, "rewritten.patch"))
	mustContain(t, combined, "--- a/src/main/java/demo/Foo.java")
	mustNotContain(t, combined, "mod/src/")
}

func TestRevertDropsOneFilePatchAndKeepsOthers(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	writeFile(t, e.foo(), strings.Replace(fooSource, "return 1;", "return 42;", 1))
	writeFile(t, e.bar(), strings.Replace(barSource, "return 2;", "return 99;", 1))
	mustOK(t, e.project, "update")

	mustOK(t, e.project, "revert", "mod/src/main/java/demo/Foo.java")
	mustEqual(t, readFile(t, e.foo()), fooSource)
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/Foo.java")); err == nil {
		t.Fatal("Foo patch should be removed")
	}
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/Bar.java")); err != nil {
		t.Fatal(err)
	}
	mustContain(t, readFile(t, e.bar()), "return 99;")
}

func TestRevertDirectoryHandlesAddedAndDeletedFiles(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	newFile := filepath.Join(e.project, "mod/src/main/java/demo/New.java")
	writeFile(t, newFile, "package demo;\nclass New {}\n")
	if err := os.Remove(e.bar()); err != nil {
		t.Fatal(err)
	}
	mustOK(t, e.project, "update")
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/New.java")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.patch("mod/src/main/java/demo/Bar.java")); err != nil {
		t.Fatal(err)
	}

	mustOK(t, e.project, "revert", "mod/src/main/java/demo")
	if _, err := os.Stat(newFile); err == nil {
		t.Fatal("New should be removed")
	}
	if _, err := os.Stat(e.bar()); err != nil {
		t.Fatal(err)
	}
	var patches []string
	_ = filepath.Walk(filepath.Join(e.project, "patches"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".patch") {
			patches = append(patches, p)
		}
		return nil
	})
	sort.Strings(patches)
	if len(patches) != 0 {
		t.Fatalf("expected no patches, found %v", patches)
	}
}

func TestRevertRefusesPathsOutsideConfiguredSources(t *testing.T) {
	e := newTestEnv(t)
	mustOK(t, e.project, "sync")
	out, code := runGitfile(t, e.project, "revert", "gitfile.json")
	if code != 1 {
		t.Fatalf("expected exit 1, got %d:\n%s", code, out)
	}
	mustContain(t, out, "not under a configured source path")
}
