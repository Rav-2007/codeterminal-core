package mcp

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A READ-ONLY PATH IS READ-ONLY IN EVERY BACKEND, and bound after the home, so
// bwrap's later mount is the one that holds (a skill's scripts, copied for one
// call, must not be changed by the script that runs them).
//
// Neuter check: bind it with --bind, or before HomeDir, and the bwrap half
// fails; grant it accessReadWrite and the landlock half fails.
func TestReadOnlyPathsAreBoundReadOnlyAfterTheHome(t *testing.T) {
	ro := filepath.Join(t.TempDir(), "skill")
	home := t.TempDir()

	if BwrapUsable() {
		stubLimiter(t, false)
		_, args, err := WrapCommand("python3", []string{"x.py"}, SandboxConfig{
			Mode: SandboxBubblewrap, WorkspaceRoot: t.TempDir(), HomeDir: home, ReadOnlyPaths: []string{ro},
		})
		if err != nil {
			t.Fatal(err)
		}
		j := joined(args)
		roBind, homeBind := "--ro-bind "+ro+" "+ro, "--bind "+home+" "+home
		if !strings.Contains(j, roBind) {
			t.Fatalf("the read-only path is not bound read-only: %s", j)
		}
		if strings.Contains(j, "--bind "+ro+" ") {
			t.Errorf("the read-only path is also bound writable: %s", j)
		}
		if strings.Index(j, roBind) < strings.Index(j, homeBind) {
			t.Errorf("the read-only path is bound before the home, so a later mount could cover it: %s", j)
		}
	}

	// Cleaned as the backends clean it: on Windows, where these policies are
	// still built, the separators turn into backslashes.
	skill := filepath.Clean("/cache/run/skill")
	p := landlockPolicyFor("", SandboxConfig{WorkspaceRoot: "/work", HomeDir: "/cache/home", ReadOnlyPaths: []string{"/cache/run/skill"}})
	if !slices.Contains(p.Rules, landlockRule{Access: accessRead, Path: skill}) {
		t.Errorf("landlock does not grant the read-only path read access: %v", p.Rules)
	}
	for _, r := range p.Rules {
		if r.Path == skill && r.Access != accessRead {
			t.Errorf("landlock grants the read-only path %s", r.Access)
		}
	}

	origLookPath := lookPath
	t.Cleanup(func() { lookPath = origLookPath })
	lookPath = func(string) (string, error) { return "/usr/bin/docker", nil }
	bin, args, err := WrapCommand("python3", []string{"x.py"}, SandboxConfig{
		Mode: SandboxDocker, WorkspaceRoot: "/work", Image: "img", ReadOnlyPaths: []string{"/cache/run/skill"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := bin + " " + strings.Join(args, " "); !strings.Contains(j, "-v "+skill+":"+skill+":ro") {
		t.Errorf("docker does not mount the read-only path read-only: %s", j)
	}
}
